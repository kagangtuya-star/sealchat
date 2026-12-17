package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	PlatformBackends    []utils.ChannelAppPlatformBackend
	Limits              channelapp.Limits
}

const (
	channelAppDefaultMaxActive   = 128
	channelAppDefaultMaxPerWorld = 32
	channelAppDefaultIdle        = 5 * time.Minute
	channelAppFaultBackoff       = 2 * time.Second
	channelAppFaultWindow        = time.Minute
	channelAppProgramCacheMax    = 64
	channelAppEventWorkers       = 32
)

type channelAppFault struct {
	generation string
	at         time.Time
	delay      time.Duration
}

func (f channelAppFault) next(generation string, now time.Time) channelAppFault {
	delay := channelAppFaultBackoff
	if f.generation == generation && now.Sub(f.at) < channelAppFaultWindow {
		delay = 2 * f.delay
		if delay > 30*time.Second {
			delay = 30 * time.Second
		}
	}
	return channelAppFault{generation: generation, at: now, delay: delay}
}

func (f channelAppFault) recoveryError(generation string, now time.Time) *channelapp.Error {
	left := f.delay - now.Sub(f.at)
	if generation != f.generation || left <= 0 {
		return nil
	}
	return &channelapp.Error{Code: channelapp.CodeRuntimeBusy, Message: "runtime is recovering from a fault",
		Details: map[string]any{"retryAfterMs": (left + time.Millisecond - 1).Milliseconds()}}
}

type channelAppRuntimeEntry struct {
	packageHash string
	instanceID  string
	worldID     string
	worldAppID  string
	generation  string
	resident    bool
	ready       chan struct{}
	runtime     *channelapp.Runtime
	err         error
}

// channelAppRuntimeManager owns the logical instance → VM mapping. A VM is
// started on demand (RPC, subscribed event, external call) or at startup,
// replaced when the generation changes and released when idle.
type channelAppRuntimeManager struct {
	mu       sync.Mutex
	config   ChannelAppRuntimeConfig
	backends map[string]channelAppPlatformBackend
	ctx      context.Context
	cancel   context.CancelFunc
	started  bool
	closed   bool
	entries  map[string]*channelAppRuntimeEntry
	faults   map[string]channelAppFault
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
		entries: map[string]*channelAppRuntimeEntry{}, faults: map[string]channelAppFault{}, programs: map[string]*channelapp.Program{},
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
	backends, err := loadChannelAppPlatformBackends(config.PlatformBackends)
	if err != nil {
		return err
	}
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
	m.backends = backends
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
		if m == channelAppRuntimes {
			m.cancel()
			reversePeers.Lock()
			for id := range reversePeers.items {
				closeTemplateBackendLocked(id)
			}
			reversePeers.Unlock()
		}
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
	revokeChannelAppExternalChanged(func(*ChannelAppExternalAccess) bool { return true }, "server is shutting down")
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
		for id, fault := range m.faults {
			if time.Since(fault.at) >= channelAppFaultWindow {
				delete(m.faults, id)
			}
		}
		var expired []*channelAppRuntimeEntry
		for id, entry := range m.entries {
			select {
			case <-entry.ready:
			default:
				continue
			}
			if entry.runtime == nil || entry.resident || entry.runtime.Busy() || time.Since(entry.runtime.LastActive()) < idle || channelAppExternalRuntimeInUse(entry.runtime) {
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
		if err != nil || channel == nil || channel.WorldID != resolved.WorldApp.WorldID || channel.Status != model.ChannelStatusActive {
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
			m.mu.Unlock()
			current, err := ResolveChannelAppInstance(instanceID)
			if err != nil || current == nil || current.Generation != resolved.Generation {
				return nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed")
			}
			m.mu.Lock()
			if m.entries[instanceID] != entry {
				m.mu.Unlock()
				continue
			}
			delete(m.entries, instanceID)
			m.mu.Unlock()
			closeChannelAppEntry(entry, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed"))
			continue
		}
		if entry == nil {
			if failure := m.faults[instanceID].recoveryError(resolved.Generation, time.Now()); failure != nil {
				m.mu.Unlock()
				return nil, failure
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
				instanceID: instanceID, worldID: resolved.Instance.WorldID, worldAppID: resolved.WorldApp.ID, packageHash: resolved.Package.Hash,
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
		m.forget(entry)
		return
	}
	runtime := entry.runtime
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		<-runtime.Done()
		revokeChannelAppExternalChanged(func(a *ChannelAppExternalAccess) bool { return a.runtime == runtime }, "runtime stopped")
		if runtime.State() == channelapp.StateFaulted {
			log.Printf("channel-app: instance=%s generation=%s faulted: %v", entry.instanceID, entry.generation, runtime.Err())
		}
		m.forget(entry)
	}()
}

func (m *channelAppRuntimeManager) forget(entry *channelAppRuntimeEntry) {
	m.mu.Lock()
	if m.entries[entry.instanceID] == entry {
		// Both the watcher and an arriving call may observe Done first. Publish
		// the cooldown atomically with removal, exactly once for this generation.
		if entry.err != nil || entry.runtime.State() == channelapp.StateFaulted {
			m.faults[entry.instanceID] = m.faults[entry.instanceID].next(entry.generation, time.Now())
		}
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
	inv := &request.Invocation
	inv.Permissions = nil
	caps := ChannelAppBackendCapabilitiesFor(resolved)
	stream := inv.Target.Type == channelapp.TargetRealtime || inv.Target.Type == channelapp.TargetStateRead
	if stream && (inv.Kind != channelapp.ExecutionForeground || !stringSetContains(caps, inv.Target.Type)) {
		return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "collaboration capability not approved")
	}
	if inv.Kind == channelapp.ExecutionForeground && stringSetContains(caps, "permissions.read") {
		inv.Permissions, err = channelAppUserPermissions(resolved, inv.UserID, inv.ChannelID)
		if err != nil {
			return nil, err
		}
	} else if stream {
		if err := channelAppExecutionChannel(resolved, inv.ChannelID); err != nil {
			return nil, err
		}
		if inv.UserID == "" || !CanReadChannelByUserId(inv.UserID, inv.ChannelID) {
			return nil, channelapp.NewError(channelapp.CodePermissionDenied, "channel access denied")
		}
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
	revokeChannelAppExternalChanged(func(access *ChannelAppExternalAccess) bool { return access.worldAppID == worldAppID }, "app configuration changed")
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
	revokeChannelAppExternalChanged(func(access *ChannelAppExternalAccess) bool { return access.instanceID == instanceID }, "app instance removed")
	channelAppRuntimes.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.instanceID == instanceID },
		channelapp.NewError(channelapp.CodeContextChanged, "app instance removed"))
}

// StopChannelAppWorldApp stops every runtime of a world app.
func StopChannelAppWorldApp(worldAppID string) {
	revokeChannelAppExternalChanged(func(access *ChannelAppExternalAccess) bool { return access.worldAppID == worldAppID }, "app removed")
	channelAppRuntimes.stopWhere(func(entry *channelAppRuntimeEntry) bool { return entry.worldAppID == worldAppID },
		channelapp.NewError(channelapp.CodeContextChanged, "app removed"))
}

// StopChannelAppWorld stops every runtime of an archived world. Data stays.
func StopChannelAppWorld(worldID string) {
	revokeChannelAppExternalChanged(func(access *ChannelAppExternalAccess) bool { return access.worldID == worldID }, "world archived")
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

// External gateway access. Each authenticated REST request or WebSocket is
// one access bound to a world app, its token revision, one instance and an
// optional target channel. Revoking an access (token reset, disable, update,
// uninstall, world archive, channel deletion, shutdown) cancels its context,
// which ends its running executions and closes its socket; executions of the
// access are ordinary external executions on the instance runtime.

// Close codes the gateway sends when the server ends an external socket.
const (
	ChannelAppExternalCloseRevoked = 4401 // the token was reset
	ChannelAppExternalCloseChanged = 4409 // app, instance, world or channel changed
)

const (
	channelAppExternalRatePerSecond = 30
	channelAppExternalMaxSockets    = 16
	// ChannelAppExternalMaxBytes bounds REST bodies/results and socket frames.
	ChannelAppExternalMaxBytes = 64 * 1024
)

// ErrChannelAppExternalUnauthorized is the single answer to a missing, wrong
// or outdated token, so callers cannot probe which world apps exist.
var ErrChannelAppExternalUnauthorized = &channelapp.Error{Code: channelapp.CodePermissionDenied, Message: "invalid external token"}

// ChannelAppExternalSocket is the transport of one gateway WebSocket. Send
// must not block; Close ends the connection with a close frame.
type ChannelAppExternalSocket interface {
	Send(data string) error
	Close(code int, reason string)
}

// ChannelAppExternalRequest locates one access. Token is checked first; the
// world app, instance and channel are only resolved for a valid token.
type ChannelAppExternalRequest struct {
	WorldAppID string
	InstanceID string
	ChannelID  string
	Token      string
	Capability string // external.rest or external.ws
}

// ChannelAppExternalAccess is one authenticated external request or socket.
type ChannelAppExternalAccess struct {
	worldAppID string
	worldID    string
	instanceID string
	channelID  string
	revision   int64
	ctx        context.Context
	cancel     context.CancelCauseFunc

	// Socket accesses only.
	connectionID string
	path         string
	generation   string
	socket       ChannelAppExternalSocket
	runtime      *channelapp.Runtime
	closeOnce    sync.Once
}

type channelAppExternalRate struct {
	second int64
	count  int
}

var channelAppExternal = struct {
	sync.Mutex
	accesses map[*ChannelAppExternalAccess]struct{}
	sockets  map[string]*ChannelAppExternalAccess
	floor    map[string]int64
	rate     map[string]*channelAppExternalRate
}{
	accesses: map[*ChannelAppExternalAccess]struct{}{},
	sockets:  map[string]*ChannelAppExternalAccess{},
	floor:    map[string]int64{},
	rate:     map[string]*channelAppExternalRate{},
}

// verifyChannelAppExternalToken compares hashes in constant time.
func verifyChannelAppExternalToken(app *model.WorldChannelAppModel, token string) bool {
	token = strings.TrimSpace(token)
	if app == nil || app.TokenHash == "" || !strings.HasPrefix(token, ChannelAppExternalTokenPrefix) || len(token) > 256 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(app.TokenHash), []byte(personalKeyHash(token))) == 1
}

// channelAppExternalTarget revalidates the instance, the approved external
// capability, the persisted run state and the target channel. Channel
// instances always target their owner channel; world instances accept an
// active channel of the same world or none.
func channelAppExternalTarget(worldAppID, instanceID, channelID, capability string) (*ResolvedChannelApp, string, error) {
	resolved, err := ResolveChannelAppInstance(instanceID)
	if err != nil || resolved == nil || resolved.WorldApp.ID != worldAppID {
		return nil, "", channelapp.NewError(channelapp.CodeNotFound, "app instance not found")
	}
	channelID = strings.TrimSpace(channelID)
	if resolved.Instance.AppScope == model.ChannelAppScopeChannel {
		if channelID != "" && channelID != resolved.Instance.ChannelID {
			return nil, "", channelapp.NewError(channelapp.CodeNotFound, "channel does not belong to this instance")
		}
		channelID = resolved.Instance.ChannelID
	} else if channelID != "" {
		channel, err := model.ChannelGet(channelID)
		if err != nil || channel == nil || channel.ID == "" || channel.WorldID != resolved.Instance.WorldID || channel.Status != model.ChannelStatusActive {
			return nil, "", channelapp.NewError(channelapp.CodeNotFound, "channel does not belong to this world")
		}
	}
	if capability != channelapp.TargetExternalREST && capability != channelapp.TargetExternalWS {
		return nil, "", channelapp.NewError(channelapp.CodeInvalidParams, "not an external target")
	}
	if !stringSetContains(ChannelAppBackendCapabilitiesFor(resolved), capability) {
		return nil, "", channelapp.NewError(channelapp.CodeCapabilityDenied, "%s is not approved for this app", capability)
	}
	if err := channelAppInvocable(resolved); err != nil {
		return nil, "", err
	}
	return resolved, channelID, nil
}

// OpenChannelAppExternal authenticates the world-app token and binds a new
// access to one instance. The access never carries a user.
func OpenChannelAppExternal(request ChannelAppExternalRequest) (*ChannelAppExternalAccess, error) {
	app, err := model.WorldChannelAppGetByID(request.WorldAppID)
	if err != nil {
		return nil, channelapp.NewError(channelapp.CodeInternal, "internal error")
	}
	if !verifyChannelAppExternalToken(app, request.Token) {
		return nil, ErrChannelAppExternalUnauthorized
	}
	resolved, channelID, err := channelAppExternalTarget(app.ID, request.InstanceID, request.ChannelID, request.Capability)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	access := &ChannelAppExternalAccess{
		worldAppID: app.ID, worldID: resolved.Instance.WorldID, instanceID: resolved.Instance.ID, channelID: channelID,
		revision: app.TokenRevision, generation: resolved.Generation, ctx: ctx, cancel: cancel,
	}
	m := channelAppRuntimes
	m.mu.Lock()
	defer m.mu.Unlock()
	running := m.started && !m.closed
	registry := &channelAppExternal
	registry.Lock()
	defer registry.Unlock()
	// A reset that committed after the hash check above has already raised
	// the floor; this access must not outlive it.
	if !running || access.revision < registry.floor[app.ID] {
		cancel(ErrChannelAppExternalUnauthorized)
		if !running {
			return nil, channelapp.NewError(channelapp.CodeContextChanged, "backend runtimes are not running")
		}
		return nil, ErrChannelAppExternalUnauthorized
	}
	registry.accesses[access] = struct{}{}
	return access, nil
}

// ChannelID is the validated target channel, empty for none.
func (a *ChannelAppExternalAccess) ChannelID() string { return a.channelID }

// InstanceID is the instance this access is bound to.
func (a *ChannelAppExternalAccess) InstanceID() string { return a.instanceID }

// Done is closed when the access is revoked or released.
func (a *ChannelAppExternalAccess) Done() <-chan struct{} { return a.ctx.Done() }

// Err is the revocation reason, or nil while the access is usable.
func (a *ChannelAppExternalAccess) Err() *channelapp.Error {
	if a.ctx.Err() == nil {
		return nil
	}
	return channelapp.AsError(context.Cause(a.ctx))
}

func channelAppExternalAllow(worldAppID string) bool {
	now := time.Now().Unix()
	registry := &channelAppExternal
	registry.Lock()
	defer registry.Unlock()
	window := registry.rate[worldAppID]
	if window == nil || window.second != now {
		if len(registry.rate) > 4096 {
			registry.rate = map[string]*channelAppExternalRate{}
		}
		window = &channelAppExternalRate{second: now}
		registry.rate[worldAppID] = window
	}
	if window.count >= channelAppExternalRatePerSecond {
		return false
	}
	window.count++
	return true
}

// invoke runs one external execution. It ends as soon as the access is
// revoked: queued work does not start and later Host calls are rejected.
// Client-driven executions are metered; onClose is not, since it follows a
// socket whose opening was already metered and must not be dropped.
func (a *ChannelAppExternalAccess) invoke(parent context.Context, target channelapp.Target, input json.RawMessage, generation string, metered bool) (json.RawMessage, error) {
	if err := a.Err(); err != nil {
		return nil, err
	}
	if metered && !channelAppExternalAllow(a.worldAppID) {
		return nil, channelapp.NewError(channelapp.CodeRateLimited, "too many external requests for this app")
	}
	resolved, _, err := channelAppExternalTarget(a.worldAppID, a.instanceID, a.channelID, target.Type)
	if err != nil {
		return nil, err
	}
	if generation == "" {
		generation = resolved.Generation
	}
	ctx, cancel := context.WithCancelCause(a.ctx)
	stop := context.AfterFunc(parent, func() { cancel(context.Cause(parent)) })
	defer func() {
		stop()
		cancel(nil)
	}()
	output, err := InvokeChannelApp(ctx, ChannelAppInvokeRequest{InstanceID: a.instanceID, Generation: generation, Invocation: channelapp.Invocation{
		Kind: channelapp.ExecutionExternal, Target: target, ChannelID: a.channelID, Input: input,
	}})
	if err != nil {
		if revoked := a.Err(); revoked != nil {
			return nil, revoked
		}
		return nil, err
	}
	return output, nil
}

// Invoke runs a REST handler registered with external.rest.
func (a *ChannelAppExternalAccess) Invoke(ctx context.Context, method, path string, input json.RawMessage) (json.RawMessage, error) {
	return a.invoke(ctx, channelapp.Target{Type: channelapp.TargetExternalREST, Method: strings.ToUpper(method), Path: path}, input, a.generation, true)
}

// Release ends a REST access.
func (a *ChannelAppExternalAccess) Release() {
	registry := &channelAppExternal
	registry.Lock()
	delete(registry.accesses, a)
	registry.Unlock()
	a.cancel(channelapp.NewError(channelapp.CodeSessionExpired, "external request finished"))
}

// AttachSocket binds a WebSocket to the access after checking that the
// instance registered path with external.ws. The socket keeps the generation
// it opened with; frames after an update end it with CONTEXT_CHANGED.
func (a *ChannelAppExternalAccess) AttachSocket(path string, socket ChannelAppExternalSocket) (string, error) {
	if err := a.Err(); err != nil {
		return "", err
	}
	resolved, _, err := channelAppExternalTarget(a.worldAppID, a.instanceID, a.channelID, channelapp.TargetExternalWS)
	if err != nil {
		return "", err
	}
	if a.generation != resolved.Generation {
		return "", channelapp.NewError(channelapp.CodeContextChanged, "app generation changed")
	}
	runtime, err := channelAppRuntimes.runtimeFor(resolved, channelAppStartupActivation(resolved))
	if err != nil {
		return "", err
	}
	if !stringSetContains(runtime.Registrations().ExternalWS, path) {
		return "", channelapp.NewError(channelapp.CodeNotFound, "no external websocket registered for %s", path)
	}
	channelAppRuntimes.mu.Lock()
	defer channelAppRuntimes.mu.Unlock()
	entry := channelAppRuntimes.entries[a.instanceID]
	if entry == nil {
		return "", channelapp.NewError(channelapp.CodeContextChanged, "app runtime changed")
	}
	select {
	case <-entry.ready:
		if entry.runtime != runtime {
			return "", channelapp.NewError(channelapp.CodeContextChanged, "app runtime changed")
		}
	default:
		return "", channelapp.NewError(channelapp.CodeContextChanged, "app runtime changed")
	}
	registry := &channelAppExternal
	registry.Lock()
	defer registry.Unlock()
	if _, ok := registry.accesses[a]; !ok || a.socket != nil {
		return "", channelapp.NewError(channelapp.CodeSessionExpired, "external access is not active")
	}
	count := 0
	for _, other := range registry.sockets {
		if other.worldAppID == a.worldAppID {
			count++
		}
	}
	if count >= channelAppExternalMaxSockets {
		return "", channelapp.NewError(channelapp.CodeQuotaExceeded, "too many external sockets for this app")
	}
	a.connectionID, a.path, a.socket = "xc_"+utils.NewID(), path, socket
	a.runtime = runtime
	registry.sockets[a.connectionID] = a
	return a.connectionID, nil
}

func channelAppExternalRuntimeInUse(runtime *channelapp.Runtime) bool {
	channelAppExternal.Lock()
	defer channelAppExternal.Unlock()
	for _, access := range channelAppExternal.sockets {
		if access.runtime == runtime {
			return true
		}
	}
	return false
}

func (a *ChannelAppExternalAccess) socketInput(extra map[string]any) json.RawMessage {
	input := map[string]any{"connectionId": a.connectionID, "path": a.path}
	if a.channelID != "" {
		input["channelId"] = a.channelID
	}
	for key, value := range extra {
		input[key] = value
	}
	raw, _ := json.Marshal(input)
	return raw
}

// Open runs the optional onOpen handler of the socket's route.
func (a *ChannelAppExternalAccess) Open(ctx context.Context) error {
	_, err := a.invoke(ctx, channelapp.Target{Type: channelapp.TargetExternalWS, Name: channelapp.ExternalWSOpen, Path: a.path}, a.socketInput(nil), a.generation, true)
	if channelapp.AsError(err) != nil && channelapp.AsError(err).Code == channelapp.CodeNotFound {
		return nil
	}
	return err
}

// Message delivers one text frame to onMessage.
func (a *ChannelAppExternalAccess) Message(ctx context.Context, data string) (json.RawMessage, error) {
	if len(data) > ChannelAppExternalMaxBytes {
		return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "frame exceeds %d bytes", ChannelAppExternalMaxBytes)
	}
	return a.invoke(ctx, channelapp.Target{Type: channelapp.TargetExternalWS, Name: channelapp.ExternalWSMessage, Path: a.path}, a.socketInput(map[string]any{"data": data}), a.generation, true)
}

// Close ends a socket access after the connection closed. onClose runs only
// while the token and app state are still valid; a revoked access gets no
// further execution.
func (a *ChannelAppExternalAccess) Close(code int, reason string) {
	a.closeOnce.Do(func() {
		registry := &channelAppExternal
		registry.Lock()
		_, active := registry.accesses[a]
		if a.connectionID != "" {
			delete(registry.sockets, a.connectionID)
		}
		registry.Unlock()
		// onClose can await Host I/O; keep it revocable until it settles.
		defer a.Release()
		if active && a.ctx.Err() == nil && a.connectionID != "" {
			ctx, cancel := context.WithTimeout(context.Background(), ChannelAppRuntimeLimits().CallTimeout)
			_, err := a.invoke(ctx, channelapp.Target{Type: channelapp.TargetExternalWS, Name: channelapp.ExternalWSClose, Path: a.path},
				a.socketInput(map[string]any{"code": code, "reason": truncateUTF8(reason, 123)}), a.generation, false)
			cancel()
			if typed := channelapp.AsError(err); typed != nil && typed.Code != channelapp.CodeNotFound && typed.Code != channelapp.CodeContextChanged {
				log.Printf("channel-app: external close instance=%s failed: %s", a.instanceID, typed.Code)
			}
		}
	})
}

func truncateUTF8(value string, max int) string {
	if len(value) <= max {
		return value
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// revokeChannelAppExternal cancels matching accesses and closes their sockets.
func revokeChannelAppExternal(match func(*ChannelAppExternalAccess) bool, cause *channelapp.Error, code int) {
	registry := &channelAppExternal
	registry.Lock()
	var revoked []*ChannelAppExternalAccess
	for access := range registry.accesses {
		if match(access) {
			access.cancel(cause)
			delete(registry.accesses, access)
			if access.connectionID != "" {
				delete(registry.sockets, access.connectionID)
			}
			revoked = append(revoked, access)
		}
	}
	registry.Unlock()
	for _, access := range revoked {
		if access.socket != nil {
			access.socket.Close(code, cause.Message)
		}
	}
}

// revokeChannelAppExternalToken raises the valid revision floor of a world
// app and revokes everything authenticated with an older token.
func revokeChannelAppExternalToken(worldAppID string, revision int64) {
	registry := &channelAppExternal
	registry.Lock()
	if registry.floor[worldAppID] < revision {
		registry.floor[worldAppID] = revision
	}
	registry.Unlock()
	revokeChannelAppExternal(func(access *ChannelAppExternalAccess) bool {
		return access.worldAppID == worldAppID && access.revision < revision
	}, channelapp.NewError(channelapp.CodeSessionExpired, "external token was reset"), ChannelAppExternalCloseRevoked)
}

func revokeChannelAppExternalChanged(match func(*ChannelAppExternalAccess) bool, message string) {
	revokeChannelAppExternal(match, channelapp.NewError(channelapp.CodeContextChanged, "%s", message), ChannelAppExternalCloseChanged)
}

// RevokeChannelAppExternalChannels ends external accesses that target
// permanently deleted channels; world instances themselves stay.
func RevokeChannelAppExternalChannels(channelIDs []string) {
	if len(channelIDs) == 0 {
		return
	}
	revokeChannelAppExternalChanged(func(access *ChannelAppExternalAccess) bool {
		return access.channelID != "" && stringSetContains(channelIDs, access.channelID)
	}, "channel deleted")
}

// channelAppExternalSocketOp implements connection.send/close for the
// runtime of the instance that owns the connection.
func channelAppExternalSocketOp(instanceID, op string, input map[string]json.RawMessage) (json.RawMessage, error) {
	var connectionID string
	_ = json.Unmarshal(input["connectionId"], &connectionID)
	registry := &channelAppExternal
	registry.Lock()
	access := registry.sockets[strings.TrimSpace(connectionID)]
	registry.Unlock()
	if access == nil || access.instanceID != instanceID || access.ctx.Err() != nil {
		return nil, channelapp.NewError(channelapp.CodeNotFound, "external connection is closed")
	}
	if op == channelapp.OpExternalWSClose {
		code := 1000
		if raw := input["code"]; len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &code); err != nil || (code != 1000 && (code < 4000 || code > 4999)) {
				return nil, channelapp.NewError(channelapp.CodeInvalidParams, "close code must be 1000 or 4000-4999")
			}
		}
		var reason string
		_ = json.Unmarshal(input["reason"], &reason)
		access.socket.Close(code, truncateUTF8(reason, 123))
		return json.RawMessage("null"), nil
	}
	var data string
	if err := json.Unmarshal(input["data"], &data); err != nil {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "send data must be a string")
	}
	if len(data) > ChannelAppExternalMaxBytes {
		return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "frame exceeds %d bytes", ChannelAppExternalMaxBytes)
	}
	if err := access.socket.Send(data); err != nil {
		return nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "external connection cannot accept more frames")
	}
	return json.RawMessage("null"), nil
}
