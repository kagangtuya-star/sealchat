package channelapp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

// Program is a compiled backend/worker.js. It is immutable and may be shared
// by runtimes of different instances; each runtime has its own heap.
type Program struct {
	name string
	prg  *goja.Program
	Size int
}

// Compile parses with source maps disabled: a sourceMappingURL comment can
// never make the parser read a host file or URL.
func Compile(name string, source []byte, limits Limits) (*Program, error) {
	limits = limits.Normalized()
	if len(source) == 0 {
		return nil, NewError(CodeInvalidParams, "backend script is empty")
	}
	if len(source) > limits.MaxSourceBytes {
		return nil, NewError(CodePayloadTooLarge, "backend script exceeds %d bytes", limits.MaxSourceBytes)
	}
	if !utf8.Valid(source) {
		return nil, NewError(CodeInvalidParams, "backend script must be UTF-8")
	}
	ast, err := goja.Parse(name, string(source), parser.WithDisableSourceMaps)
	if err != nil {
		return nil, NewError(CodeInvalidParams, "backend script syntax error: %s", truncate(err.Error(), 300))
	}
	prg, err := goja.CompileAST(ast, false)
	if err != nil {
		return nil, NewError(CodeInvalidParams, "backend script compile error: %s", truncate(err.Error(), 300))
	}
	return &Program{name: name, prg: prg, Size: len(source)}, nil
}

// State is the lifecycle state of one runtime.
type State string

const (
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateDraining State = "draining"
	StateFaulted  State = "faulted"
	StateStopped  State = "stopped"
)

var (
	errSliceBudget   = &Error{Code: CodeTimeout, Message: "script exceeded its execution budget"}
	errRuntimeClosed = &Error{Code: CodeContextChanged, Message: "runtime stopped"}
)

// Runtime is one logical instance's VM plus its single-goroutine event loop.
// Every Goja call — handlers, promise resolution, timers, socket callbacks —
// happens on that goroutine; host I/O runs elsewhere and only returns JSON.
type Runtime struct {
	program  *Program
	host     Host
	instance InstanceInfo
	limits   Limits

	jobs    chan *invocationJob
	wake    chan struct{}
	stopReq chan *Error
	done    chan struct{}

	stopOnce   sync.Once
	baseCtx    context.Context
	baseCancel context.CancelCauseFunc

	state         atomic.Value // State
	closeErr      atomic.Pointer[Error]
	lastActive    atomic.Int64
	pendingCount  atomic.Int32
	timerCount    atomic.Int32
	socketCount   atomic.Int32
	registrations Registrations

	intMu       sync.Mutex
	sliceActive bool
	sliceSeq    uint64

	in inbox

	// Owned by the runtime goroutine.
	vm            *goja.Runtime
	jsonParse     goja.Callable
	jsonStringify goja.Callable
	freeze        goja.Callable
	errorCtor     goja.Value
	current       *Execution
	trackStack    []*Execution
	inSlice       bool
	burst         sliceBurst
	sliceTimer    *time.Timer
	initializing  bool
	faultErr      *Error
	handlers      handlerTable
	pending       map[*Execution]*pendingExec
	ops           map[int64]*pendingOp
	nextOp        int64
	timers        map[int64]*jsTimer
	nextTimer     int64
	sockets       map[int64]*jsSocket
	nextSocket    int64
	hostSem       chan struct{}
	stopping      bool
	skipStart     bool
	dispatchAll   goja.Callable
}

type handlerTable struct {
	realtime, stateRead goja.Callable
	rpc                 map[string]goja.Callable
	events              map[string][]goja.Value
	rest                map[RouteKey]goja.Callable
	ws                  map[string]*wsHandlers
	start               goja.Callable
}

type wsHandlers struct {
	open, message, close goja.Callable
}

// New compiles nothing: it instantiates program in a fresh VM, runs module
// initialization within InitBudget and starts the event loop. Handler
// registration is only possible during initialization.
func New(program *Program, host Host, instance InstanceInfo, limits Limits) (*Runtime, error) {
	return newRuntime(program, host, instance, limits, false)
}

func newRuntime(program *Program, host Host, instance InstanceInfo, limits Limits, skipStart bool) (*Runtime, error) {
	if program == nil || host == nil {
		return nil, NewError(CodeInvalidParams, "program and host are required")
	}
	limits = limits.Normalized()
	baseCtx, baseCancel := context.WithCancelCause(context.Background())
	r := &Runtime{
		program: program, host: host, instance: instance, limits: limits,
		jobs: make(chan *invocationJob, limits.QueueSize), wake: make(chan struct{}, 1),
		stopReq: make(chan *Error, 1), done: make(chan struct{}),
		baseCtx: baseCtx, baseCancel: baseCancel,
		pending: map[*Execution]*pendingExec{}, ops: map[int64]*pendingOp{},
		timers: map[int64]*jsTimer{}, sockets: map[int64]*jsSocket{},
		hostSem: make(chan struct{}, limits.MaxHostIO), skipStart: skipStart,
	}
	r.in.timers = map[int64]struct{}{}
	r.state.Store(StateStarting)
	r.touch()
	ready := make(chan error, 1)
	go r.loop(ready)
	if err := <-ready; err != nil {
		<-r.done
		return nil, err
	}
	return r, nil
}

// Instance returns the identity this runtime was created for.
func (r *Runtime) Instance() InstanceInfo { return r.instance }

// Registrations returns the frozen handler table.
func (r *Runtime) Registrations() Registrations {
	// Copies keep empty lists non-nil so they serialize as [] like the Node adapter.
	result := r.registrations
	result.RPC = append(make([]string, 0, len(result.RPC)), result.RPC...)
	result.Events = append(make([]string, 0, len(result.Events)), result.Events...)
	result.ExternalREST = append(make([]RouteKey, 0, len(result.ExternalREST)), result.ExternalREST...)
	result.ExternalWS = append(make([]string, 0, len(result.ExternalWS)), result.ExternalWS...)
	return result
}

func (r *Runtime) State() State { return r.state.Load().(State) }

// Done is closed when the event loop has exited.
func (r *Runtime) Done() <-chan struct{} { return r.done }

// Err is the reason the runtime stopped, or nil while running.
func (r *Runtime) Err() *Error { return r.closeErr.Load() }

// Busy reports suspended executions, timers, sockets or queued work. An idle
// runtime may be released; its memory is not persistent state.
func (r *Runtime) Busy() bool {
	return r.pendingCount.Load() > 0 || r.timerCount.Load() > 0 || r.socketCount.Load() > 0 || len(r.jobs) > 0
}

func (r *Runtime) LastActive() time.Time { return time.UnixMilli(r.lastActive.Load()) }

func (r *Runtime) touch() { r.lastActive.Store(time.Now().UnixMilli()) }

// Close stops accepting work, fails suspended executions with cause, closes
// timers and sockets and interrupts a running slice. It does not wait.
func (r *Runtime) Close(cause *Error) {
	if cause == nil {
		cause = errRuntimeClosed
	}
	r.stopOnce.Do(func() {
		r.stopReq <- cause
		r.intMu.Lock()
		if r.sliceActive {
			r.vm.Interrupt(cause)
		}
		r.intMu.Unlock()
	})
}

// Wait blocks until the event loop exits or ctx ends.
func (r *Runtime) Wait(ctx context.Context) error {
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type invocationJob struct {
	inv      Invocation
	ctx      context.Context
	deadline time.Time
	result   chan invocationResult
}

type invocationResult struct {
	value json.RawMessage
	err   *Error
}

// Invoke queues one execution and waits for its result. The deadline starts
// at enqueue: the earlier of ctx's deadline and CallTimeout. A full queue or
// too many suspended executions yields RUNTIME_BUSY instead of growing.
func (r *Runtime) Invoke(ctx context.Context, inv Invocation) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	switch inv.Kind {
	case ExecutionForeground:
		if inv.UserID == "" || inv.Lease == "" {
			return nil, NewError(CodeUserContextRequired, "foreground execution requires a session lease")
		}
	case ExecutionDelegated:
		if inv.UserID == "" || inv.Lease == "" {
			return nil, NewError(CodeUserContextRequired, "delegated execution requires a user and a delegation lease")
		}
		if inv.Caller == nil || (inv.Caller.Type != "app" && inv.Caller.Type != "mcp") {
			return nil, NewError(CodeInvalidParams, "delegated execution requires a trusted caller")
		}
		if inv.Target.Type != TargetRPC {
			return nil, NewError(CodeInvalidParams, "delegated executions only run rpc handlers")
		}
	case ExecutionBackground, ExecutionExternal:
		if inv.UserID != "" || inv.Lease != "" {
			return nil, NewError(CodeInvalidParams, "only foreground executions carry a user")
		}
	default:
		return nil, NewError(CodeInvalidParams, "unknown execution kind")
	}
	if inv.Kind != ExecutionDelegated && (inv.Caller != nil || inv.ReadOnly) {
		return nil, NewError(CodeInvalidParams, "only delegated executions carry a caller")
	}
	if len(inv.Input) > r.limits.MaxPayloadBytes {
		return nil, NewError(CodePayloadTooLarge, "input exceeds %d bytes", r.limits.MaxPayloadBytes)
	}
	if len(inv.Input) > 0 && !json.Valid(inv.Input) {
		return nil, NewError(CodeInvalidParams, "input must be JSON")
	}
	deadline := time.Now().Add(r.limits.CallTimeout)
	if value, ok := ctx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	job := &invocationJob{inv: inv, ctx: ctx, deadline: deadline, result: make(chan invocationResult, 1)}
	select {
	case <-r.done:
		return nil, r.closedError()
	default:
	}
	select {
	case r.jobs <- job:
	default:
		return nil, NewError(CodeRuntimeBusy, "runtime queue is full")
	}
	r.signalWake()
	timer := time.NewTimer(time.Until(deadline) + 50*time.Millisecond)
	defer timer.Stop()
	select {
	case result := <-job.result:
		return result.value, errOrNil(result.err)
	case <-ctx.Done():
		return nil, AsError(ctx.Err())
	case <-timer.C:
		return nil, NewError(CodeTimeout, "execution deadline exceeded")
	case <-r.done:
		select {
		case result := <-job.result:
			return result.value, errOrNil(result.err)
		default:
			return nil, r.closedError()
		}
	}
}

func errOrNil(err *Error) error {
	if err == nil {
		return nil
	}
	return err
}

func (r *Runtime) closedError() *Error {
	if err := r.closeErr.Load(); err != nil {
		return err
	}
	return errRuntimeClosed
}

func (r *Runtime) signalWake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func newExecutionID() string {
	var buf [12]byte
	_, _ = rand.Read(buf[:])
	return "x" + hex.EncodeToString(buf[:])
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

var (
	rpcNamePattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)
	topicPattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$`)
	routePathRegexp = regexp.MustCompile(`^/([A-Za-z0-9._~-]+(/[A-Za-z0-9._~-]+)*)?$`)
)

// ValidRoutePath reports whether path is an acceptable external route.
func ValidRoutePath(path string) bool {
	if len(path) > 128 || !routePathRegexp.MatchString(path) {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

var restMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}

// Validate instantiates program against a host that rejects every call and
// returns its registrations. Used by package validation and the checker.
func Validate(program *Program, limits Limits) (Registrations, error) {
	rt, err := newRuntime(program, rejectingHost{}, InstanceInfo{InstanceID: "validate", Scope: "channel"}, limits, true)
	if err != nil {
		return Registrations{}, err
	}
	registrations := rt.Registrations()
	rt.Close(nil)
	<-rt.Done()
	return registrations, nil
}

type rejectingHost struct{}

func (rejectingHost) Call(context.Context, *Execution, string, json.RawMessage) (json.RawMessage, error) {
	return nil, NewError(CodeNotSupported, "validation host")
}

func (rejectingHost) Connect(context.Context, *Execution, json.RawMessage, func(SocketEvent)) (Socket, error) {
	return nil, NewError(CodeNotSupported, "validation host")
}

func (rejectingHost) Log(*Execution, string, string) {}

var errNotInitializing = errors.New("handlers can only be registered during module initialization")

var errNotObject = errors.New("argument must be an object")
