package api

import (
	"context"
	"errors"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/service"
)

type LocalTheaterChatSender struct{}

func (LocalTheaterChatSender) SendTheaterChat(_ context.Context, request service.TheaterChatSendRequest) (*service.TheaterChatSendResult, error) {
	if channelUsersMapGlobal == nil || userId2ConnInfoGlobal == nil {
		return nil, errors.New("chat connection registry unavailable")
	}
	var user model.UserModel
	if err := model.GetDB().Where("id = ?", request.ActorID).First(&user).Error; err != nil {
		return nil, err
	}
	var members []*model.MemberModel
	if err := model.GetDB().Where("user_id = ?", request.ActorID).Find(&members).Error; err != nil {
		return nil, err
	}
	ctx := &ChatContext{
		User: &user, Members: members, Echo: request.ClientID,
		ChannelUsersMap: channelUsersMapGlobal, UserId2ConnInfo: userId2ConnInfoGlobal,
	}
	value, err := apiMessageCreate(ctx, &apiMessageCreateRequest{
		ChannelID: request.ChannelID, Content: request.Content, ClientID: request.ClientID,
		IdentityID: request.IdentityID, IdentityVariantID: request.IdentityVariantID, ICMode: request.ICMode,
	})
	if err != nil {
		return nil, err
	}
	message, ok := value.(*protocol.Message)
	if !ok || message == nil || message.ID == "" {
		return nil, errors.New("chat message send denied")
	}
	return &service.TheaterChatSendResult{MessageID: message.ID}, nil
}
