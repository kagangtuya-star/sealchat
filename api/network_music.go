package api

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/service"
	"sealchat/utils"
)

func networkMusicAccess(c *fiber.Ctx, channel string) (string, bool) {
	user := getCurUser(c)
	if user == nil || channel == "" || ensureChannelMembership(user.ID, channel) != nil {
		return "", false
	}
	ch, err := model.ChannelGet(channel)
	if err != nil || ch == nil || ch.WorldID == "" || ch.Status != "active" || ch.IsPrivate {
		return "", false
	}
	if pm.CanWithSystemRole(user.ID, pm.PermModAdmin) {
		return ch.WorldID, true
	}
	if !service.IsWorldMember(ch.WorldID, user.ID) || !pm.CanWithChannelRole(user.ID, channel, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
		return "", false
	}
	return ch.WorldID, utils.GetConfig().Audio.AllowWorldAudioWorkbench && service.IsWorldAdmin(ch.WorldID, user.ID)
}

func networkMusicRead(c *fiber.Ctx) error {
	channel := strings.TrimSpace(c.Query("channelId"))
	world, manage := networkMusicAccess(c, channel)
	if world == "" {
		return wrapErrorStatus(c, 403, nil, "仅频道成员可收听")
	}
	c.Set("Cache-Control", "private, no-store")
	state, err := service.NetworkMusic(world, channel, manage, nil)
	if err != nil {
		return wrapErrorStatus(c, 500, nil, "读取网络音乐失败")
	}
	return c.JSON(state)
}

func networkMusicReport(c *fiber.Ctx) error {
	var req struct {
		ChannelID string `json:"channelId"`
		ID        string `json:"id"`
		Status    string `json:"status"`
	}
	if len(c.Body()) > 1024 || c.BodyParser(&req) != nil {
		return wrapErrorStatus(c, 400, nil, "无效回执")
	}
	world, _ := networkMusicAccess(c, req.ChannelID)
	if world == "" {
		return wrapErrorStatus(c, 403, nil, "仅频道成员可回执")
	}
	state, err := service.NetworkMusic(world, req.ChannelID, false, nil)
	if err != nil {
		return wrapErrorStatus(c, 500, nil, "读取广播失败")
	}
	if state.Current != nil && state.Current.ID == req.ID {
		service.ReportNetworkMusic(req.ID, getCurUser(c).ID, req.Status)
	}
	return c.SendStatus(204)
}

func networkMusicWrite(c *fiber.Ctx) error {
	var req struct {
		ChannelID string `json:"channelId"`
		Text      string `json:"text"`
		service.MusicCommand
	}
	if len(c.Body()) > 16384 || c.BodyParser(&req) != nil {
		return wrapErrorStatus(c, 400, nil, "无效音乐请求")
	}
	world, manage := networkMusicAccess(c, req.ChannelID)
	if !manage {
		return wrapErrorStatus(c, 403, nil, "仅世界管理员可管理网络音乐")
	}
	if req.Action == "resolve" {
		card, err := service.ResolveMusic(c.UserContext(), req.Text, true)
		if err != nil {
			return wrapErrorStatus(c, 400, nil, err.Error())
		}
		return c.JSON(card)
	}
	state, err := service.NetworkMusic(world, req.ChannelID, true, &req.MusicCommand)
	switch {
	case errors.Is(err, service.ErrMusicConflict):
		return wrapErrorStatus(c, 409, nil, err.Error())
	case errors.Is(err, service.ErrMusicLink), errors.Is(err, service.ErrMusicAction):
		return wrapErrorStatus(c, 400, nil, err.Error())
	case err != nil:
		return wrapErrorStatus(c, 500, nil, "更新网络音乐失败")
	}
	// Invalidate only. Channel-specific cards and GM collections never enter the world event.
	broadcastEventToWorld(world, &protocol.Event{Type: protocol.EventNetworkMusicUpdated, Channel: &protocol.Channel{WorldID: world}})
	return c.JSON(state)
}
