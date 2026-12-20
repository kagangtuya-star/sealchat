package api

import (
	"encoding/json"
	"time"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"
	"sealchat/service"
)

func adminTemplateBackend(c *fiber.Ctx) error {
	if err := requirePlatformAdmin(c); err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	var state service.TemplateBackendState
	var err error
	id := c.Params("templateId")
	if c.Method() == fiber.MethodGet {
		state, err = service.GetTemplateBackendState(id)
	} else {
		var body struct {
			Mode string `json:"mode"`
		}
		if err := c.BodyParser(&body); err != nil {
			return wrapErrorStatus(c, 400, nil, "请求体解析失败")
		}
		state, err = service.SetTemplateBackendMode(id, getCurUser(c).ID, body.Mode)
	}
	if err != nil {
		return channelAppErrorResponse(c, err)
	}
	return c.JSON(state)
}

func upgradeTemplateBackend(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	if !websocket.IsWebSocketUpgrade(c) {
		return c.SendStatus(fiber.StatusUpgradeRequired)
	}
	token, _ := channelAppExternalBearer(c.Get(fiber.HeaderAuthorization))
	ticket, err := service.AuthenticateTemplateBackend(c.Params("templateId"), token)
	if err != nil {
		c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	c.Locals("templateBackendTicket", ticket)
	return templateBackendSocket(c)
}

var templateBackendSocket = websocket.New(func(raw *websocket.Conn) {
	ticket, ok := raw.Locals("templateBackendTicket").(*service.TemplateBackendTicket)
	if !ok {
		return
	}
	peer, err := ticket.Attach()
	if err != nil {
		_ = raw.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "connection rejected"), time.Now().Add(time.Second))
		return
	}
	defer peer.Close()
	raw.SetReadLimit(int64(service.ChannelAppRuntimeLimits().MaxPayloadBytes) + 4096)
	_ = raw.SetReadDeadline(time.Now().Add(75 * time.Second))
	raw.SetPongHandler(func(string) error { return raw.SetReadDeadline(time.Now().Add(75 * time.Second)) })
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer raw.Close()
		tick := time.NewTicker(25 * time.Second)
		defer tick.Stop()
		_ = raw.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if raw.WriteJSON(fiber.Map{"type": "ready", "version": 1}) != nil {
			return
		}
		for {
			select {
			case <-peer.Done():
				return
			case <-tick.C:
				if raw.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
					return
				}
			case req := <-peer.Requests():
				select {
				case <-peer.Done():
					return
				default:
				}
				if req.Context.Err() != nil {
					continue
				}
				_ = raw.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if raw.WriteJSON(req) != nil {
					return
				}
			}
		}
	}()
	defer func() { peer.Close(); <-writerDone }()
	for {
		kind, body, err := raw.ReadMessage()
		if err != nil || kind != websocket.TextMessage {
			return
		}
		var reply service.TemplateBackendReply
		if json.Unmarshal(body, &reply) != nil || peer.Reply(reply) != nil {
			return
		}
	}
})
