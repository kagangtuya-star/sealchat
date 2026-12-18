package api

import (
	"encoding/json"
	"errors"
	"hash/maphash"
	"net/url"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/protocol"
	"sealchat/service"
)

// BindWorldScreenBoardRoutes registers the shared screen annotation board.
// It deliberately lives beside, not inside, the clue board routes: the clue
// board contract only accepts boardKey=main.
func BindWorldScreenBoardRoutes(group fiber.Router) {
	group.Get("/:worldId/screen-board", worldScreenBoardGetHandler)
	group.Post("/:worldId/screen-board/ops", worldScreenBoardOperationHandler)
	group.Get("/:worldId/screen-board/library", screenLibraryHandler)
	group.Get("/:worldId/screen-board/library/:id", screenLibraryHandler)
	group.Post("/:worldId/screen-board/library", screenLibraryHandler)
	group.Get("/:worldId/screen-board/images/:id", screenImageHandler)
}

func screenImageHandler(c *fiber.Ctx) error {
	user, err := worldClueBoardUser(c)
	if err != nil {
		return err
	}
	att, err := service.ScreenImage(c.Params("worldId"), user, c.Params("id"), c.Query("board"))
	if err != nil {
		return worldScreenBoardError(c, err)
	}
	reader, err := service.OpenAttachmentRead(c.Context(), att)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	c.Set("Cache-Control", "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	setAttachmentContentType(c, att)
	return c.SendStream(reader, int(att.Size))
}

func screenLibraryHandler(c *fiber.Ctx) error {
	user, err := worldClueBoardUser(c)
	if err != nil {
		return err
	}
	world := c.Params("worldId")
	c.Set("Cache-Control", "private, no-store")
	var result any
	if c.Method() == fiber.MethodPost {
		if len(c.Body()) > worldClueBoardRequestLimit {
			return worldScreenBoardError(c, service.ErrWorldClueBoardTooLarge)
		}
		var item service.ScreenDraft
		if json.Unmarshal(c.Body(), &item) != nil {
			return worldScreenBoardError(c, service.ErrWorldClueBoardInvalid)
		}
		result, err = service.ScreenDraftWrite(world, user, item, c.Query("remove") == "1")
	} else if id := c.Params("id"); id != "" {
		key, decodeErr := url.PathUnescape(id)
		if decodeErr != nil {
			return worldScreenBoardError(c, service.ErrWorldClueBoardInvalid)
		}
		result, err = service.ScreenDraftGet(world, user, key)
	} else {
		result, err = service.ScreenDraftList(world, user)
	}
	if err != nil {
		return worldScreenBoardError(c, err)
	}
	return c.JSON(result)
}

// Screen board writes are serialized per world inside this process so the
// broadcast for revision N is always enqueued before the one for N+1. The
// service keeps its revision predicate for multi-process safety.
var worldScreenBoardLocks [256]sync.Mutex
var screenLockSeed = maphash.MakeSeed()

func worldScreenBoardLock(worldID string) *sync.Mutex {
	return &worldScreenBoardLocks[maphash.String(screenLockSeed, worldID)%uint64(len(worldScreenBoardLocks))]
}

func worldScreenBoardError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, service.ErrWorldScreenBoardStale):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": "画板内容已变化，过期操作未保存，请重新同步", "code": "stale"})
	case errors.Is(err, service.ErrWorldScreenBoardInactive):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "屏幕共享展示尚未开启", "code": "inactive"})
	case errors.Is(err, service.ErrWorldClueBoardDenied), errors.Is(err, service.ErrWorldArchiveForbidden):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权修改屏幕画板", "code": "denied"})
	case errors.Is(err, service.ErrWorldClueBoardTooLarge):
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{"message": "屏幕画板内容超过 8MiB 限制", "code": "too-large"})
	case errors.Is(err, service.ErrWorldClueBoardConflict):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": "屏幕画板正在被其他成员更新", "code": "conflict"})
	case errors.Is(err, service.ErrWorldNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在或已失效", "code": "not-found"})
	case errors.Is(err, service.ErrWorldClueBoardInvalid), errors.Is(err, service.ErrWorldClueBoardUnsupported):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error(), "code": "invalid"})
	default:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "屏幕画板操作失败"})
	}
}

func worldScreenBoardGetHandler(c *fiber.Ctx) error {
	userID, err := worldClueBoardUser(c)
	if err != nil {
		return err
	}
	item, err := service.WorldScreenBoardGet(c.Params("worldId"), userID, c.Query("summary") == "1")
	if err != nil {
		return worldScreenBoardError(c, err)
	}
	return c.JSON(item)
}

func worldScreenBoardOperationHandler(c *fiber.Ctx) error {
	userID, err := worldClueBoardUser(c)
	if err != nil {
		return err
	}
	if len(c.Body()) > worldClueBoardRequestLimit {
		return worldScreenBoardError(c, service.ErrWorldClueBoardTooLarge)
	}
	var body service.WorldScreenBoardOperationInput
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return worldScreenBoardError(c, service.ErrWorldClueBoardInvalid)
	}
	worldID := c.Params("worldId")
	lock := worldScreenBoardLock(worldID)
	lock.Lock()
	defer lock.Unlock()
	result, err := service.WorldScreenBoardApplyOperation(worldID, userID, body)
	if err != nil {
		return worldScreenBoardError(c, err)
	}
	if result.Changed {
		operation := body.Operation
		broadcastWorldScreenBoardChanged(protocol.WorldScreenBoardEventPayload{
			WorldID: result.WorldID, Revision: result.Revision, UpdatedBy: userID, ClientID: body.ClientID,
			Operation: &operation, Presentation: result.Presentation, Frame: result.Frame,
		})
	}
	return c.JSON(result.WorldScreenBoardWriteResult)
}

// broadcastWorldScreenBoardChanged enqueues synchronously (under the world
// lock) to every member connection currently in the world. Enqueueing is
// non-blocking, so per-connection order follows revision order.
func broadcastWorldScreenBoardChanged(board protocol.WorldScreenBoardEventPayload) {
	if board.Operation != nil && board.Operation.SourceID != "" {
		// Do not publish the private library key. A missing op requests a fresh snapshot.
		board.Operation = nil
	}
	recipients, err := buildOnlineWorldMemberRecipients(board.WorldID, userId2ConnInfoGlobal)
	if err != nil {
		return
	}
	if board.Operation != nil {
		raw, marshalErr := json.Marshal(board.Operation)
		if marshalErr != nil || len(raw) > service.WorldClueBoardRealtimeEventMaxBytes {
			board.Operation = nil
		}
	}
	payload := struct {
		protocol.Event
		Op protocol.Opcode `json:"op"`
	}{Event: protocol.Event{Type: protocol.EventWorldScreenBoardChanged, Timestamp: time.Now().Unix(), WorldScreenBoard: &board}, Op: protocol.OpEvent}
	for _, userID := range recipients {
		conns, ok := userId2ConnInfoGlobal.Load(userID)
		if !ok || conns == nil {
			continue
		}
		conns.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
			if info != nil && !info.IsGuest && !info.IsObserver && info.currentWorldID() == board.WorldID {
				writeConnJSONAndPrune(conns, conn, payload)
			}
			return true
		})
	}
}
