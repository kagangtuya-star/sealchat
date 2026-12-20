package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
)

const reverseTokenPrefix = "scrb_"
const reversePendingLimit = 64

var reversePeers = struct {
	sync.Mutex
	items map[string]*TemplateBackendPeer
}{items: make(map[string]*TemplateBackendPeer)}

func templateBackendRecord(id string) (*model.ChannelIFormTemplateModel, error) {
	var item model.ChannelIFormTemplateModel
	err := model.GetDB().Select("id", "enabled", "archived", "reverse_backend_hash").
		Where("id = ? AND package_hash <> ''", id).Limit(1).Find(&item).Error
	if err != nil {
		return nil, err
	}
	if item.ID == "" {
		return nil, ErrChannelAppNotFound
	}
	return &item, nil
}

type TemplateBackendState struct {
	Mode      string `json:"mode"`
	Connected bool   `json:"connected"`
	Token     string `json:"token,omitempty"`
}

func GetTemplateBackendState(id string) (TemplateBackendState, error) {
	item, err := templateBackendRecord(id)
	if err != nil {
		return TemplateBackendState{}, err
	}
	if item.ReverseBackendHash == "" {
		return TemplateBackendState{Mode: "outbound"}, nil
	}
	reversePeers.Lock()
	defer reversePeers.Unlock()
	p := reversePeers.items[id]
	return TemplateBackendState{Mode: "reverse", Connected: p != nil && p.hash == item.ReverseBackendHash && item.Enabled && !item.Archived}, nil
}

// SetTemplateBackendMode is called only by the platform-admin transport.
// Re-selecting reverse rotates the token; switching back revokes it.
func SetTemplateBackendMode(id, actor, mode string) (TemplateBackendState, error) {
	var token, hash string
	switch mode {
	case "reverse":
		secret, err := randomPersonalKey(32)
		if err != nil {
			return TemplateBackendState{}, err
		}
		token = reverseTokenPrefix + secret
		hash = personalKeyHash(token)
	case "outbound":
	default:
		return TemplateBackendState{}, channelAppInvalid("未知的连接方式")
	}
	reversePeers.Lock()
	defer reversePeers.Unlock()
	q := model.GetDB().Model(&model.ChannelIFormTemplateModel{}).Where("id = ? AND package_hash <> ''", id)
	if mode == "reverse" {
		q = q.Where("enabled = ? AND archived = ?", true, false)
	}
	res := q.Updates(map[string]any{"reverse_backend_hash": hash, "updated_by": actor, "updated_at": time.Now()})
	if res.Error != nil {
		return TemplateBackendState{}, res.Error
	}
	if res.RowsAffected == 0 {
		return TemplateBackendState{}, ErrChannelAppNotFound
	}
	closeTemplateBackendLocked(id)
	return TemplateBackendState{Mode: mode, Token: token}, nil
}

func closeTemplateBackendLocked(id string) {
	if p := reversePeers.items[id]; p != nil {
		delete(reversePeers.items, id)
		close(p.done)
	}
}

func DisconnectTemplateBackend(id string) {
	reversePeers.Lock()
	defer reversePeers.Unlock()
	closeTemplateBackendLocked(id)
}

// The short-lived handshake ticket never contains the plaintext credential.
type TemplateBackendTicket struct{ id, hash string }

func AuthenticateTemplateBackend(id, token string) (*TemplateBackendTicket, error) {
	if !strings.HasPrefix(token, reverseTokenPrefix) {
		return nil, ErrChannelAppExternalUnauthorized
	}
	item, err := templateBackendRecord(id)
	if err != nil || !item.Enabled || item.Archived || item.ReverseBackendHash == "" ||
		subtle.ConstantTimeCompare([]byte(item.ReverseBackendHash), []byte(personalKeyHash(token))) != 1 {
		return nil, ErrChannelAppExternalUnauthorized
	}
	return &TemplateBackendTicket{id: strings.Clone(id), hash: item.ReverseBackendHash}, nil
}

type TemplateBackendRequest struct {
	Context     context.Context `json:"-"`
	Type        string          `json:"type"`
	RequestID   string          `json:"requestId"`
	TemplateRef string          `json:"templateRef"`
	WorldID     string          `json:"worldId"`
	WorldAppID  string          `json:"worldAppId"`
	InstanceID  string          `json:"instanceId"`
	ChannelID   string          `json:"channelId"`
	Payload     json.RawMessage `json:"payload"`
}

type TemplateBackendReply struct {
	Type      string          `json:"type"`
	RequestID string          `json:"requestId"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body"`
}

type TemplateBackendPeer struct {
	id, hash string
	out      chan TemplateBackendRequest
	done     chan struct{}
	mu       sync.Mutex
	pending  map[string]chan TemplateBackendReply
}

func (t *TemplateBackendTicket) Attach() (*TemplateBackendPeer, error) {
	reversePeers.Lock()
	defer reversePeers.Unlock()
	item, err := templateBackendRecord(t.id)
	if channelAppRuntimes.ctx.Err() != nil {
		return nil, ErrChannelAppExternalUnauthorized
	}
	if err != nil || !item.Enabled || item.Archived || item.ReverseBackendHash != t.hash {
		return nil, ErrChannelAppExternalUnauthorized
	}
	if reversePeers.items[t.id] != nil {
		return nil, ErrChannelAppConflict
	}
	p := &TemplateBackendPeer{id: t.id, hash: t.hash, out: make(chan TemplateBackendRequest, reversePendingLimit), done: make(chan struct{}), pending: make(map[string]chan TemplateBackendReply)}
	reversePeers.items[t.id] = p
	return p, nil
}

func (p *TemplateBackendPeer) Requests() <-chan TemplateBackendRequest { return p.out }
func (p *TemplateBackendPeer) Done() <-chan struct{}                   { return p.done }
func (p *TemplateBackendPeer) Close() {
	reversePeers.Lock()
	defer reversePeers.Unlock()
	if reversePeers.items[p.id] == p {
		closeTemplateBackendLocked(p.id)
	}
}
func (p *TemplateBackendPeer) Reply(r TemplateBackendReply) error {
	if r.Type != "response" || r.RequestID == "" || r.Status < 200 || r.Status > 599 || len(r.Body) == 0 {
		return errors.New("invalid backend response")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ch := p.pending[r.RequestID]; ch != nil {
		delete(p.pending, r.RequestID)
		ch <- r
	}
	return nil
}

func callReverseBackend(parent context.Context, template *model.ChannelIFormTemplateModel, app *ResolvedChannelApp, channelID string, raw json.RawMessage) (json.RawMessage, error) {
	input, err := platformBackendInput(raw)
	if err != nil {
		return nil, err
	}
	reversePeers.Lock()
	p := reversePeers.items[template.ID]
	reversePeers.Unlock()
	offline := channelapp.NewError(channelapp.CodeAppError, "platform backend offline")
	if p == nil || p.hash != template.ReverseBackendHash {
		return nil, offline
	}
	limits := ChannelAppRuntimeLimits()
	if len(input.JSON) > limits.MaxPayloadBytes {
		return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "backend payload too large")
	}
	timeout := limits.CallTimeout
	if input.TimeoutMs > 0 && int64(input.TimeoutMs) < timeout.Milliseconds() {
		timeout = time.Duration(input.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	id := rand.Text()
	req := TemplateBackendRequest{Context: ctx, Type: "request", RequestID: id, TemplateRef: app.WorldApp.TemplateRef, WorldID: app.WorldApp.WorldID, WorldAppID: app.WorldApp.ID, InstanceID: app.Instance.ID, ChannelID: channelID, Payload: input.JSON}
	reply := make(chan TemplateBackendReply, 1)
	p.mu.Lock()
	if len(p.pending) >= reversePendingLimit {
		p.mu.Unlock()
		return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "platform backend busy")
	}
	p.pending[id] = reply
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
	select {
	case <-p.done:
		return nil, offline
	case p.out <- req:
	default:
		return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "platform backend busy")
	}
	select {
	case <-p.done:
		return nil, offline
	case <-ctx.Done():
		return nil, channelapp.NewError(channelapp.CodeTimeout, "platform backend call ended")
	case r := <-reply:
		return json.Marshal(map[string]any{"status": r.Status, "ok": r.Status < 300, "headers": map[string]string{"content-type": "application/json"}, "json": r.Body, "text": string(r.Body)})
	}
}
