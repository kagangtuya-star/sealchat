package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"sealchat/pkg/channelapp"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/service"
)

// channelAppForegroundPort is the API implementation of
// service.ChannelAppForegroundActionPort. It accepts only a live call lease,
// rebuilds the chat context from that lease's real connection and runs the
// unchanged apiMessageCreate, so roles, send permission, idempotency, dice,
// broadcast, attachments and notifications stay on the normal path. The user
// is never chosen by the script, and nothing falls back to an installer or
// administrator identity.
type channelAppForegroundPort struct{}

func (channelAppForegroundPort) SendMessage(ctx context.Context, request service.ChannelAppForegroundMessage) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, channelapp.NewError(channelapp.CodeSessionExpired, "execution has ended")
	}
	session, ok := lockChannelAppLease(request.Lease)
	if !ok {
		return nil, channelapp.NewError(channelapp.CodeSessionExpired, "foreground session is no longer valid")
	}
	defer session.info.channelAppActionMu.Unlock()
	if ctx.Err() != nil || session.user.ID != request.UserID || session.channelID != request.ChannelID ||
		session.instanceID != request.InstanceID || session.generation != request.Generation {
		return nil, channelapp.NewError(channelapp.CodeSessionExpired, "foreground session is no longer valid")
	}
	chatCtx := &ChatContext{
		Conn: session.conn, User: session.info.User, ConnInfo: session.info,
		ChannelUsersMap: channelUsersMapGlobal, UserId2ConnInfo: userId2ConnInfoGlobal,
	}
	if chatCtx.IsReadOnly() {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "read-only connection")
	}
	if !pm.CanWithChannelRole(session.user.ID, session.channelID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "no permission to send messages in this channel")
	}
	clientID := fmt.Sprintf("channel_app:%s:%s:%d", request.InstanceID, request.ExecutionID, request.ActionSeq)
	if len(clientID) > 100 {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "message id is too long")
	}
	chatCtx.channelAppAction = &channelAppActionMarker{instanceID: request.InstanceID, clientID: clientID}
	value, err := apiMessageCreate(chatCtx, &apiMessageCreateRequest{
		ChannelID: session.channelID, QuoteID: request.ReplyTo, Content: request.Text, ClientID: clientID,
		IdentityID: request.IdentityID, IdentityVariantID: request.IdentityVariantID, ICMode: request.ICMode,
	})
	if err != nil {
		typed := channelapp.AsError(embedPublicError(err))
		if typed.Code == channelapp.CodeInternal {
			return nil, channelapp.NewError(channelapp.CodePermissionDenied, "message was rejected")
		}
		return nil, typed
	}
	message, ok := value.(*protocol.Message)
	if !ok || message == nil || message.ID == "" {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "message was rejected")
	}
	return json.Marshal(map[string]any{
		"id": message.ID, "channelId": session.channelID, "userId": session.user.ID, "clientId": clientID,
		"createdAt": message.CreatedAt,
	})
}

// authorizeChannelAppMessage accepts a channel_app client id only from the
// foreground adapter that generated it, and only while the user can still
// use the instance in this channel.
func authorizeChannelAppMessage(ctx *ChatContext, channelID, clientID string) error {
	marker := ctx.channelAppAction
	if marker == nil || marker.clientID != clientID {
		return errors.New("PERMISSION_DENIED: reserved client id")
	}
	_, _, err := resolveChannelExtensionScope(ctx, embedScopeRequest{ChannelID: channelID, Scope: service.ChannelExtensionScope{Type: "app", ID: marker.instanceID}}, "backend.call")
	return err
}

func channelAppEventPayload(channelID string, scope service.ChannelExtensionScope, eventID, topic string, payload any) *protocol.ChannelIFormEmbedEventPayload {
	return &protocol.ChannelIFormEmbedEventPayload{
		EventID: eventID, ChannelID: channelID, ScopeType: scope.Type, ScopeID: scope.ID,
		Topic: topic, Op: "event", Payload: payload, At: time.Now().UnixMilli(),
	}
}
