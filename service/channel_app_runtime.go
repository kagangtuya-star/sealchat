package service

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

// ChannelAppRuntimeConfig is the deployment configuration of backend
// runtimes. Zero values take the documented defaults.
type ChannelAppRuntimeConfig struct {
	MaxActiveRuntimes   int
	MaxRuntimesPerWorld int
	IdleTimeout         time.Duration
	NetworkAllow        []string
	Limits              channelapp.Limits
}

const (
	channelAppDefaultMaxActive   = 128
	channelAppDefaultMaxPerWorld = 32
	channelAppDefaultIdle        = 5 * time.Minute
	channelAppFaultBackoff       = 10 * time.Second
	channelAppProgramCacheMax    = 64
	channelAppEventWorkers       = 32
)

type channelAppRuntimeEntry struct {
	instanceID string
	worldID    string
	worldAppID string
	generation string
	resident   bool
	ready      chan struct{}
	runtime    *channelapp.Runtime
	err        error
}

// channelAppRuntimeManager owns the logical instance → VM mapping. A VM is
// started on demand (RPC, subscribed event, external call) or at startup,
// replaced when the generation changes and released when idle.
type channelAppRuntimeManager struct {
	mu       sync.Mutex
	config   ChannelAppRuntimeConfig
	ctx      context.Context
	cancel   context.CancelFunc
	started  bool
	closed   bool
	entries  map[string]*channelAppRuntimeEntry
	faults   map[string]time.Time
	programs map[string]*channelapp.Program
	order    []string
	compile  chan struct{}
	events   chan struct{}
	wg       sync.WaitGroup

	shutdownOnce sync.Once
	shutdownDone chan struct{}
}

var channelAppRuntimes = newChannelAppRuntimeManager()

func newChannelAppRuntimeManager() *channelAppRuntimeManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &channelAppRuntimeManager{
		ctx: ctx, cancel: cancel, config: normalizeChannelAppRuntimeConfig(ChannelAppRuntimeConfig{}),
		entries: map[string]*channelAppRuntimeEntry{}, faults: map[string]time.Time{}, programs: map[string]*channelapp.Program{},
		compile: make(chan struct{}, 2), events: make(chan struct{}, channelAppEventWorkers),
		shutdownDone: make(chan struct{}),
	}
}

func normalizeChannelAppRuntimeConfig(config ChannelAppRuntimeConfig) ChannelAppRuntimeConfig {
	if config.MaxActiveRuntimes <= 0 {
		config.MaxActiveRuntimes = channelAppDefaultMaxActive
	}
	if config.MaxRuntimesPerWorld <= 0 {
		config.MaxRuntimesPerWorld = channelAppDefaultMaxPerWorld
	}
	if config.IdleTimeout <= 0 {
		config.IdleTimeout = channelAppDefaultIdle
	}
	config.Limits = config.Limits.Normalized()
	return config
}

// ChannelAppRuntimeLimits is the effective deployment policy used by imports,
// archive reads, the RPC transport and runtime creation. Configuration changes
// require a server restart, so a running manager keeps one immutable policy.
func ChannelAppRuntimeLimits() channelapp.Limits {
	m := channelAppRuntimes
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return m.config.Limits
	}
	if config := utils.GetConfig(); config != nil {
		return config.ChannelApp.RuntimeLimits()
	}
	return channelapp.DefaultLimits()
}

// StartChannelAppRuntimes applies configuration, starts the idle reaper and
// activates startup instances. parent is the process lifetime context.
func StartChannelAppRuntimes(parent context.Context, config ChannelAppRuntimeConfig) error {
	if err := SetChannelAppEgressExceptions(config.NetworkAllow); err != nil {
		return err
	}
	m := channelAppRuntimes
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return nil
	}
	m.started = true
	m.config = normalizeChannelAppRuntimeConfig(config)
	m.mu.Unlock()
	context.AfterFunc(parent, func() { m.shutdown(5 * time.Second) })
	m.wg.Add(1)
	go m.reaper()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.activateStartup("")
	}()
	return nil
}

// ShutdownChannelAppRuntimes stops every runtime and waits up to timeout for
// their event loops; called before the database is closed.
func ShutdownChannelAppRuntimes(timeout time.Duration) {
	channelAppRuntimes.shutdown(timeout)
}

// shutdown is idempotent; every caller waits for the same completion so the
// database is never closed while another caller is still stopping runtimes.
func (m *channelAppRuntimeManager) shutdown(timeout time.Duration) {
	m.shutdownOnce.Do(func() {
		go func() {
			m.stopAll(timeout)
			close(m.shutdownDone)
		}()
	})
	select {
	case <-m.shutdownDone:
	case <-time.After(timeout + time.Second):
	}
}

func (m *channelAppRuntimeManager) stopAll(timeout time.Duration) {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	entries := make([]*channelAppRuntimeEntry, 0, len(m.entries))
	for _, entry := range m.entries {
		entries = append(entries, entry)
	}
	m.entries = map[string]*channelAppRuntimeEntry{}
	m.mu.Unlock()
	deadline := time.Now().Add(timeout)
	cause := channelapp.NewError(channelapp.CodeContextChanged, "server is shutting down")
	for _, entry := range entries {
		closeChannelAppEntry(entry, cause)
	}
	for _, entry := range entries {
		if entry.runtime != nil {
			select {
			case <-entry.runtime.Done():
			case <-time.After(time.Until(deadline)):
			}
		}
	}
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		log.Printf("channel-app: shutdown timed out waiting for background work")
	}
}

func closeChannelAppEntry(entry *channelAppRuntimeEntry, cause *channelapp.Error) {
	<-entry.ready
	if entry.runtime != nil {
		entry.runtime.Close(cause)
	}
}

func (m *channelAppRuntimeManager) reaper() {
	defer m.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		idle := m.config.IdleTimeout
		var expired []*channelAppRuntimeEntry
		for id, entry := range m.entries {
			select {
			case <-entry.ready:
			default:
				continue
			}
			if entry.runtime == nil || entry.resident || entry.runtime.Busy() || time.Since(entry.runtime.LastActive()) < idle {
				continue
			}
			delete(m.entries, id)
			expired = append(expired, entry)
		}
		m.mu.Unlock()
		for _, entry := range expired {
			entry.runtime.Close(channelapp.NewError(channelapp.CodeContextChanged, "runtime released after idle timeout"))
		}
	}
}

// program returns the compiled worker of a package, compiling at most two at
// a time. Compilation is synchronous and cannot be interrupted, so it is
// bounded by source size and concurrency instead.
func (m *channelAppRuntimeManager) program(pkg *model.EmbedPackageModel) (*channelapp.Program, error) {
	m.mu.Lock()
	if program, ok := m.programs[pkg.Hash]; ok {
		m.mu.Unlock()
		return program, nil
	}
	limits := m.config.Limits
	m.mu.Unlock()
	select {
	case m.compile <- struct{}{}:
	case <-m.ctx.Done():
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "server is shutting down")
	}
	defer func() { <-m.compile }()
	source, err := readChannelAppWorker(pkg, limits)
	if err != nil {
		log.Printf("channel-app: read worker package=%s failed: %v", pkg.Hash, err)
		return nil, channelapp.NewError(channelapp.CodeInternal, "backend code is unavailable")
	}
	program, err := channelapp.Compile(ChannelAppBackendEntry, source, limits)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.programs[pkg.Hash]; !ok {
		m.programs[pkg.Hash] = program
		m.order = append(m.order, pkg.Hash)
		for len(m.order) > channelAppProgramCacheMax {
			delete(m.programs, m.order[0])
			m.order = m.order[1:]
		}
	}
	return m.programs[pkg.Hash], nil
}

// channelAppInvocable checks the persisted state that gates every backend
// invocation and returns the backend status code for the failure.
func channelAppInvocable(resolved *ResolvedChannelApp) error {
	if resolved.Manifest.Backend == nil {
		return channelapp.NewError(channelapp.CodeNotSupported, "this app has no backend")
	}
	if !resolved.WorldApp.Enabled {
		return channelapp.NewError(channelapp.CodeContextChanged, "app is disabled")
	}
	if err := requireActiveWorld(resolved.Instance.WorldID); err != nil {
		return channelapp.NewError(channelapp.CodeContextChanged, "world is not active")
	}
	if resolved.Instance.AppScope == model.ChannelAppScopeChannel {
		channel, err := model.ChannelGet(resolved.Instance.ChannelID)
		if err != nil || channel == nil || channel.Status != model.ChannelStatusActive {
			return channelapp.NewError(channelapp.CodeContextChanged, "channel is not active")
		}
	}
	if missing := channelAppMissingConfig(resolved); len(missing) > 0 {
		return &channelapp.Error{Code: channelapp.CodeConfigRequired, Message: "required configuration is missing", Details: map[string]any{"missing": missing}}
	}
	return nil
}

// runtimeFor returns a running VM of the resolved generation, replacing an
// older generation and enforcing global/per-world limits.
func (m *channelAppRuntimeManager) runtimeFor(resolved *ResolvedChannelApp, resident bool) (*channelapp.Runtime, error) {
	instanceID := resolved.Instance.ID
	for attempt := 0; attempt < 2; attempt++ {
		m.mu.Lock()
		if m.closed || !m.started {
			m.mu.Unlock()
			return nil, channelapp.NewError(channelapp.CodeContextChanged, "backend runtimes are not running")
		}
		entry := m.entries[instanceID]
		if entry != nil && entry.generation != resolved.Generation {
			delete(m.entries, instanceID)
			m.mu.Unlock()
			closeChannelAppEntry(entry, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed"))
			continue
		}
		if entry == nil {
			if faultedAt, ok := m.faults[instanceID]; ok && time.Since(faultedAt) < channelAppFaultBackoff {
				m.mu.Unlock()
				return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "runtime is recovering from a fault")
			}
			worldCount := 0
			for _, other := range m.entries {
				if other.worldID == resolved.Instance.WorldID {
					worldCount++
				}
			}
			if len(m.entries) >= m.config.MaxActiveRuntimes || worldCount >= m.config.MaxRuntimesPerWorld {
				m.mu.Unlock()
				return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "too many active app runtimes")
			}
			entry = &channelAppRuntimeEntry{
				instanceID: instanceID, worldID: resolved.Instance.WorldID, worldAppID: resolved.WorldApp.ID,
				generation: resolved.Generation, resident: resident, ready: make(chan struct{}),
			}
			m.entries[instanceID] = entry
			m.mu.Unlock()
			m.start(entry, resolved)
		} else {
			if resident {
				entry.resident = true
			}
			m.mu.Unlock()
		}
		<-entry.ready
		if entry.err != nil {
			return nil, entry.err
		}
		select {
		case <-entry.runtime.Done():
			m.forget(entry)
			continue
		default:
		}
		return entry.runtime, nil
	}
	return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "runtime could not be started")
}

func (m *channelAppRuntimeManager) start(entry *channelAppRuntimeEntry, resolved *ResolvedChannelApp) {
	defer close(entry.ready)
	program, err := m.program(resolved.Package)
	if err == nil {
		m.mu.Lock()
		limits := m.config.Limits
		m.mu.Unlock()
		info := channelapp.InstanceInfo{
			InstanceID: resolved.Instance.ID, AppID: resolved.WorldApp.AppID, Scope: resolved.Instance.AppScope,
			WorldID: resolved.Instance.WorldID, OwnerChannelID: resolved.Instance.ChannelID, Generation: resolved.Generation,
		}
		entry.runtime, err = channelapp.New(program, newChannelAppHost(resolved), info, limits)
	}
	if err != nil {
		typed := channelapp.AsError(err)
		entry.err = typed
		log.Printf("channel-app: start instance=%s generation=%s failed: %s", entry.instanceID, entry.generation, typed.Code)
		m.mu.Lock()
		if m.entries[entry.instanceID] == entry {
			delete(m.entries, entry.instanceID)
		}
		m.faults[entry.instanceID] = time.Now()
		m.mu.Unlock()
		return
	}
	runtime := entry.runtime
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		<-runtime.Done()
		if runtime.State() == channelapp.StateFaulted {
			log.Printf("channel-app: instance=%s generation=%s faulted: %v", entry.instanceID, entry.generation, runtime.Err())
			m.mu.Lock()
			m.faults[entry.instanceID] = time.Now()
			m.mu.Unlock()
		}
		m.forget(entry)
	}()
}

func (m *channelAppRuntimeManager) forget(entry *channelAppRuntimeEntry) {
	m.mu.Lock()
	if m.entries[entry.instanceID] == entry {
		delete(m.entries, entry.instanceID)
	}
	m.mu.Unlock()
}

// stopWhere closes matching runtimes; they restart lazily with the current
// persisted generation.
func (m *channelAppRuntimeManager) stopWhere(match func(*channelAppRuntimeEntry) bool, cause *channelapp.Error) {
	m.mu.Lock()
	var stopped []*channelAppRuntimeEntry
	for id, entry := range m.entries {
		if match(entry) {
			delete(m.entries, id)
			stopped = append(stopped, entry)
		}
	}
	m.mu.Unlock()
	for _, entry := range stopped {
		closeChannelAppEntry(entry, cause)
	}
}

// ChannelAppInvokeRequest is one invocation of an app instance backend.
// Generation, when set, must match the current persisted generation.
type ChannelAppInvokeRequest struct {
	InstanceID string
	Generation string
	Invocation channelapp.Invocation
}

// InvokeChannelApp resolves the instance from persistent state and runs the
// invocation on its current-generation runtime.
func InvokeChannelApp(ctx context.Context, request ChannelAppInvokeRequest) (json.RawMessage, error) {
	resolved, err := ResolveChannelAppInstance(request.InstanceID)
	if err != nil || resolved == nil {
		return nil, channelapp.NewError(channelapp.CodeNotFound, "app instance not found")
	}
	if request.Generation != "" && request.Generation != resolved.Generation {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed")
	}
	if err := channelAppInvocable(resolved); err != nil {
		return nil, err
	}
	runtime, err := channelAppRuntimes.runtimeFor(resolved, channelAppStartupActivation(resolved))
	if err != nil {
		return nil, err
	}
	return runtime.Invoke(ctx, request.Invocation)
}

// DispatchChannelAppExternal is the scheduling entry for the external
// gateway: an external execution without user on the instance runtime. The
// token check belongs to the gateway; the approved capability is checked here.
func DispatchChannelAppExternal(ctx context.Context, worldAppID, instanceID string, target channelapp.Target, input json.RawMessage) (json.RawMessage, error) {
	resolved, err := ResolveChannelAppInstance(instanceID)
	if err != nil || resolved == nil || resolved.WorldApp.ID != worldAppID {
		return nil, channelapp.NewError(channelapp.CodeNotFound, "app instance not found")
	}
	capability := target.Type
	if capability != channelapp.TargetExternalREST && capability != channelapp.TargetExternalWS {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "not an external target")
	}
	if !stringSetContains(ChannelAppBackendCapabilitiesFor(resolved), capability) {
		return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "%s is not approved for this app", capability)
	}
	channelID := ""
	if resolved.Instance.AppScope == model.ChannelAppScopeChannel {
		channelID = resolved.Instance.ChannelID
	}
	return InvokeChannelApp(ctx, ChannelAppInvokeRequest{InstanceID: instanceID, Generation: resolved.Generation, Invocation: channelapp.Invocation{
		Kind: channelapp.ExecutionExternal, Target: target, ChannelID: channelID, Input: input,
	}})
}

func channelAppStartupActivation(resolved *ResolvedChannelApp) bool {
	return resolved.Manifest.Backend != nil && resolved.Manifest.Backend.Activation == "startup"
}

// ChannelAppBackendStatus describes whether the backend can run.
func ChannelAppBackendStatus(resolved *ResolvedChannelApp) string {
	if resolved == nil || resolved.Manifest.Backend == nil {
		return ChannelAppBackendNone
	}
	if len(channelAppMissingConfig(resolved)) > 0 {
		return ChannelAppBackendConfigRequired
	}
	return ChannelAppBackendEnabled
}

// activateStartup starts startup-activated instances, of one world app or
// of all apps when worldAppID is empty.
func (m *channelAppRuntimeManager) activateStartup(worldAppID string) {
	query := model.GetDB().Model(&model.WorldChannelAppModel{}).Where("enabled = ?", true)
	if worldAppID != "" {
		query = query.Where("id = ?", worldAppID)
	}
	var apps []*model.WorldChannelAppModel
	if err := query.Find(&apps).Error; err != nil {
		log.Printf("channel-app: list startup apps failed: %v", err)
		return
	}
	for _, app := range apps {
		instances, err := model.ChannelAppInstanceList(app.ID)
		if err != nil {
			continue
		}
		for _, instance := range instances {
			if m.ctx.Err() != nil {
				return
			}
			resolved, err := resolveChannelAppWithRoot(instance, app)
			if err != nil || !channelAppStartupActivation(resolved) || channelAppInvocable(resolved) != nil {
				continue
			}
			if _, err := m.runtimeFor(resolved, true); err != nil {
				log.Printf("channel-app: startup activation instance=%s failed: %v", instance.ID, err)
			}
		}
	}
}

// refreshWorldApp stops runtimes of a world app after its code, approval or
// enabled state changed; startup instances come back with the new state.
func (m *channelAppRuntimeManager) refreshWorldApp(worldAppID string) {
	m.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.worldAppID == worldAppID },
		channelapp.NewError(channelapp.CodeContextChanged, "app configuration changed"))
	ActivateChannelAppStartup(worldAppID)
}

// ActivateChannelAppStartup starts startup instances of a world app that are
// not running yet, without touching running ones.
func ActivateChannelAppStartup(worldAppID string) {
	m := channelAppRuntimes
	m.mu.Lock()
	running := m.started && !m.closed
	if running {
		m.wg.Add(1)
	}
	m.mu.Unlock()
	if !running {
		return
	}
	go func() {
		defer m.wg.Done()
		m.activateStartup(worldAppID)
	}()
}

// StopChannelAppInstance stops one instance runtime (uninstall).
func StopChannelAppInstance(instanceID string) {
	channelAppRuntimes.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.instanceID == instanceID },
		channelapp.NewError(channelapp.CodeContextChanged, "app instance removed"))
}

// StopChannelAppWorldApp stops every runtime of a world app.
func StopChannelAppWorldApp(worldAppID string) {
	channelAppRuntimes.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.worldAppID == worldAppID },
		channelapp.NewError(channelapp.CodeContextChanged, "app removed"))
}

// StopChannelAppWorld stops every runtime of an archived world. Data stays.
func StopChannelAppWorld(worldID string) {
	channelAppRuntimes.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.worldID == worldID },
		channelapp.NewError(channelapp.CodeContextChanged, "world archived"))
}

// RefreshChannelAppWorldApp restarts a world app on its current state.
func RefreshChannelAppWorldApp(worldAppID string) { channelAppRuntimes.refreshWorldApp(worldAppID) }

// refreshChannelAppTemplateFollowers restarts world apps that follow a
// platform template whose package changed.
func refreshChannelAppTemplateFollowers(templateID string) {
	var ids []string
	if err := model.GetDB().Model(&model.WorldChannelAppModel{}).Where("template_ref = ?", "platform:"+templateID).Pluck("id", &ids).Error; err != nil {
		return
	}
	for _, id := range ids {
		RefreshChannelAppWorldApp(id)
	}
}

// ChannelAppMessageEvent is the trimmed, publicly visible projection of a
// chat message given to backend subscribers. It never carries whisper,
// deleted, archived or revoked messages.
type ChannelAppMessageEvent struct {
	Message struct {
		ID        string `json:"id"`
		ChannelID string `json:"channelId"`
		Content   string `json:"content"`
		ICMode    string `json:"icMode"`
		CreatedAt int64  `json:"createdAt"`
		FromApp   bool   `json:"fromApp"`
	} `json:"message"`
	Actor struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"actor"`
}

// DispatchChannelAppMessageCreated routes a persisted public message to app
// backends subscribed to message.created in that channel (channel instances)
// or its world (world instances). Delivery is asynchronous and best effort.
func DispatchChannelAppMessageCreated(messageID string) {
	m := channelAppRuntimes
	m.mu.Lock()
	running := m.started && !m.closed
	m.mu.Unlock()
	if !running || strings.TrimSpace(messageID) == "" {
		return
	}
	var message model.MessageModel
	if err := model.GetDB().Where("id = ?", messageID).Limit(1).Find(&message).Error; err != nil || message.ID == "" {
		return
	}
	if message.IsWhisper || message.WhisperTo != "" || message.IsDeleted || message.IsRevoked || message.IsArchived {
		return
	}
	channel, err := model.ChannelGet(message.ChannelID)
	if err != nil || channel == nil || channel.WorldID == "" || channel.Status != model.ChannelStatusActive {
		return
	}
	var event ChannelAppMessageEvent
	event.Message.ID, event.Message.ChannelID, event.Message.ICMode = message.ID, message.ChannelID, message.ICMode
	event.Message.Content = message.Content
	if len(event.Message.Content) > 8*1024 {
		event.Message.Content = event.Message.Content[:8*1024]
	}
	event.Message.CreatedAt = message.CreatedAt.UnixMilli()
	event.Message.FromApp = message.ClientID != nil && strings.HasPrefix(*message.ClientID, "channel_app:")
	event.Actor.ID, event.Actor.Name = message.UserID, message.SenderMemberName
	payload, err := json.Marshal(event)
	if err != nil {
		return
	}
	channelAppDispatchTopic(channel.WorldID, channel.ID, "", "message.created", payload)
}

// DispatchChannelAppFrontendEvent routes an app event published by the
// instance frontend to the same instance backend when it subscribes.
func DispatchChannelAppFrontendEvent(instanceID, channelID, topic string, payload json.RawMessage) {
	if ChannelAppReservedTopic(topic) {
		return
	}
	resolved, err := ResolveChannelAppInstance(instanceID)
	if err != nil || resolved == nil {
		return
	}
	channelAppDispatchTopic(resolved.Instance.WorldID, channelID, instanceID, topic, payload)
}

func channelAppDispatchTopic(worldID, channelID, onlyInstance, topic string, payload json.RawMessage) {
	m := channelAppRuntimes
	query := model.GetDB().Where("world_id = ? AND world_app_id <> ?", worldID, "").
		Where("(app_scope = ? AND channel_id = ?) OR (app_scope = ? AND channel_id = ?)", model.ChannelAppScopeWorld, "", model.ChannelAppScopeChannel, channelID)
	if onlyInstance != "" {
		query = query.Where("id = ?", onlyInstance)
	}
	var instances []*model.ChannelIFormModel
	if err := query.Find(&instances).Error; err != nil {
		return
	}
	roots := map[string]*model.WorldChannelAppModel{}
	for _, instance := range instances {
		root, ok := roots[instance.WorldAppID]
		if !ok {
			root, _ = model.WorldChannelAppGetByID(instance.WorldAppID)
			roots[instance.WorldAppID] = root
		}
		resolved, err := resolveChannelAppWithRoot(instance, root)
		if err != nil || resolved.Manifest.Backend == nil || !stringSetContains(resolved.Manifest.Backend.Subscriptions, topic) ||
			!stringSetContains(ChannelAppBackendCapabilitiesFor(resolved), "events.subscribe") || channelAppInvocable(resolved) != nil {
			continue
		}
		select {
		case m.events <- struct{}{}:
		default:
			log.Printf("channel-app: event %s dropped for instance=%s (dispatch queue full)", topic, instance.ID)
			continue
		}
		m.wg.Add(1)
		go func(resolved *ResolvedChannelApp) {
			defer m.wg.Done()
			defer func() { <-m.events }()
			runtime, err := m.runtimeFor(resolved, channelAppStartupActivation(resolved))
			if err != nil {
				return
			}
			if !runtime.Registrations().HasEvent(topic) {
				return
			}
			_, err = runtime.Invoke(m.ctx, channelapp.Invocation{
				Kind: channelapp.ExecutionBackground, ChannelID: channelID,
				Target: channelapp.Target{Type: channelapp.TargetEvent, Name: topic}, Input: payload,
			})
			if err != nil {
				log.Printf("channel-app: event %s instance=%s failed: %s", topic, resolved.Instance.ID, channelapp.AsError(err).Code)
			}
		}(resolved)
	}
}
