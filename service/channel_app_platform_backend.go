package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

type channelAppPlatformBackend struct {
	endpoint string
	key      []byte
}

func loadChannelAppPlatformBackends(config []utils.ChannelAppPlatformBackend) (map[string]channelAppPlatformBackend, error) {
	backends := make(map[string]channelAppPlatformBackend, len(config))
	for i, item := range config {
		ref := strings.TrimSpace(item.TemplateRef)
		origin, id, err := ParseChannelIFormTemplateRef(ref)
		u, urlErr := url.Parse(item.Endpoint)
		key := os.Getenv(item.KeyEnv)
		_, duplicate := backends[ref]
		if err != nil || origin != "platform" || ref != "platform:"+id || duplicate ||
			urlErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
			u.RawQuery != "" || u.ForceQuery || len(key) < 32 {
			return nil, fmt.Errorf("channelApp.platformBackends[%d]: expected unique platform template, fixed HTTPS endpoint and signing key of at least 32 bytes", i)
		}
		backends[ref] = channelAppPlatformBackend{endpoint: item.Endpoint, key: []byte(key)}
	}
	return backends, nil
}

func platformBackendInput(raw json.RawMessage) (channelAppFetchArgs, error) {
	var input channelAppFetchArgs
	if err := json.Unmarshal(raw, &input); err != nil || !strings.EqualFold(input.Method, "POST") ||
		len(input.Headers) != 0 || input.Body != nil || len(input.JSON) == 0 {
		return input, channelapp.NewError(channelapp.CodeInvalidParams, "platform backend expects POST with json and no custom headers or body")
	}
	return input, nil
}

func (b channelAppPlatformBackend) call(ctx context.Context, app *ResolvedChannelApp, channelID string, raw json.RawMessage) (json.RawMessage, error) {
	input, err := platformBackendInput(raw)
	if err != nil {
		return nil, err
	}
	args, err := b.signedRequest(app, channelID, input.JSON)
	if err != nil {
		return nil, err
	}
	args.TimeoutMs = input.TimeoutMs
	return channelAppFetchRequest(ctx, channelAppNetworkOrigins(app), args, false)
}

func (b channelAppPlatformBackend) signedRequest(app *ResolvedChannelApp, channelID string, payload json.RawMessage) (channelAppFetchArgs, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return channelAppFetchArgs{}, channelapp.NewError(channelapp.CodeAppError, "could not sign platform backend request")
	}
	// Keep untrusted application payload nested; the envelope is host-owned.
	body, err := json.Marshal(map[string]any{
		"version": 1, "audience": b.endpoint, "timestamp": time.Now().Unix(), "nonce": hex.EncodeToString(nonce),
		"templateRef": app.WorldApp.TemplateRef, "worldId": app.WorldApp.WorldID, "worldAppId": app.WorldApp.ID,
		"instanceId": app.Instance.ID, "channelId": channelID, "payload": payload,
	})
	if err != nil {
		return channelAppFetchArgs{}, channelapp.NewError(channelapp.CodeInvalidParams, "invalid platform backend payload")
	}
	mac := hmac.New(sha256.New, b.key)
	mac.Write(body)
	return channelAppFetchArgs{URL: b.endpoint, Method: "POST", JSON: body,
		Headers: map[string]string{"X-SealChat-Signature": hex.EncodeToString(mac.Sum(nil))}}, nil
}
