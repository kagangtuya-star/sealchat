package api

import (
	"encoding/json"
	"errors"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"sealchat/service"
)

func boardCopyError(c *fiber.Ctx, err error) error {
	var quota *service.AudioQuotaExceededError
	switch {
	case errors.Is(err, service.ErrBoardCopyDenied):
		return wrapErrorStatus(c, 403, nil, err.Error())
	case errors.Is(err, service.ErrBoardCopyInvalid):
		return wrapErrorStatus(c, 400, nil, err.Error())
	case errors.As(err, &quota):
		return wrapErrorStatus(c, 409, nil, quota.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		return wrapErrorStatus(c, 404, nil, "复制任务不存在")
	default:
		return wrapErrorStatus(c, 500, nil, "处理音效板复制任务失败")
	}
}

func boardCopyTargets(c *fiber.Ctx) error {
	targets, err := service.BoardCopyTargets(getCurUser(c).ID, c.Query("sourceWorldId"))
	if err != nil {
		return boardCopyError(c, err)
	}
	return c.JSON(targets)
}

func boardCopySubmit(preview bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req service.BoardCopyRequest
		if len(c.Body()) > 512*1024 || json.Unmarshal(c.Body(), &req) != nil {
			return wrapErrorStatus(c, 400, nil, "音效板配置无效或超过 512 KB")
		}
		actor := getCurUser(c).ID
		if preview {
			result, err := service.PreviewBoardCopy(actor, req)
			if err != nil {
				return boardCopyError(c, err)
			}
			return c.JSON(result)
		}
		id, err := service.StartBoardCopy(actor, req)
		if err != nil {
			return boardCopyError(c, err)
		}
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"id": id})
	}
}

func boardCopyInbox(c *fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	id := c.Params("id")
	items, err := service.BoardCopyInbox(getCurUser(c).ID, id)
	if err != nil {
		return boardCopyError(c, err)
	}
	if id != "" {
		return c.JSON(items[0])
	}
	return c.JSON(items)
}

func boardCopyAck(c *fiber.Ctx) error {
	if err := service.AckBoardCopy(getCurUser(c).ID, c.Params("id")); err != nil {
		return boardCopyError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}
