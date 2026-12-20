package channelapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

// inbox collects work posted by host goroutines; the runtime goroutine
// drains it after every wake. Timer fires are a set keyed by timer id, so a
// burst of fires can never exceed one queued tick per timer.
type inbox struct {
	mu           sync.Mutex
	completions  []opCompletion
	timers       map[int64]struct{}
	socketEvents []socketDelivery
	socketQueued map[int64]int
}

type opCompletion struct {
	id      int64
	result  json.RawMessage
	err     error
	socket  Socket
	connect bool
}

type socketDelivery struct {
	id    int64
	event SocketEvent
}

type pendingOp struct {
	exec    *Execution
	resolve func(any) error
	reject  func(any) error
	socket  int64
}

type pendingExec struct {
	exec      *Execution
	promise   *goja.Promise
	respond   func(json.RawMessage, *Error)
	callerCtx context.Context
	onSettle  func(*Error)
}

type jsTimer struct {
	id       int64
	fn       goja.Callable
	args     []goja.Value
	interval time.Duration
	timer    *time.Timer
	running  bool
	again    bool
}

type jsSocket struct {
	id        int64
	socket    Socket
	onMessage goja.Callable
	onClose   goja.Callable
	backlog   []SocketEvent
	closed    bool
}

// tracker implements goja.AsyncContextTracker: a promise reaction resumes
// with the execution that was current when it was registered, so a
// continuation never inherits the identity of whoever resolved the promise.
type tracker struct{ r *Runtime }

func (t tracker) Grab() interface{} {
	if t.r.current == nil {
		return nil
	}
	return t.r.current
}

func (t tracker) Resumed(value interface{}) {
	t.r.trackStack = append(t.r.trackStack, t.r.current)
	exec, _ := value.(*Execution)
	t.r.current = exec
}

func (t tracker) Exited() {
	n := len(t.r.trackStack)
	if n == 0 {
		t.r.current = nil
		return
	}
	t.r.current = t.r.trackStack[n-1]
	t.r.trackStack = t.r.trackStack[:n-1]
}

func (r *Runtime) loop(ready chan<- error) {
	defer close(r.done)
	if err := r.initVM(); err != nil {
		r.state.Store(StateFaulted)
		r.closeErr.Store(AsError(err))
		r.baseCancel(err)
		ready <- err
		return
	}
	r.state.Store(StateRunning)
	ready <- nil
	r.runStart()
	for {
		r.publishCounters()
		if r.faultErr != nil {
			r.shutdown(r.faultErr, StateFaulted)
			return
		}
		select {
		case cause := <-r.stopReq:
			r.shutdown(cause, StateStopped)
			return
		default:
		}
		select {
		case cause := <-r.stopReq:
			r.shutdown(cause, StateStopped)
			return
		case job := <-r.jobs:
			r.touch()
			r.startInvocation(job)
		case <-r.wake:
		}
		r.drainInbox()
		r.checkPending()
	}
}

func (r *Runtime) publishCounters() {
	r.pendingCount.Store(int32(len(r.pending)))
	r.timerCount.Store(int32(len(r.timers)))
	r.socketCount.Store(int32(len(r.sockets)))
}

func (r *Runtime) initVM() (err error) {
	vm := goja.New()
	r.vm = vm
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	vm.SetMaxCallStackSize(r.limits.MaxCallStackSize)
	vm.SetAsyncContextTracker(tracker{r})
	jsonObject := vm.Get("JSON").ToObject(vm)
	r.jsonParse, _ = goja.AssertFunction(jsonObject.Get("parse"))
	r.jsonStringify, _ = goja.AssertFunction(jsonObject.Get("stringify"))
	r.freeze, _ = goja.AssertFunction(vm.Get("Object").ToObject(vm).Get("freeze"))
	r.errorCtor = vm.Get("Error")
	// The multi-handler event dispatcher is plain JS created before the
	// worker runs, so every handler starts within one call (promise jobs run
	// after all of them, as in the Node adapter) and later patches of
	// Promise or Reflect cannot change it.
	dispatch, err := vm.RunString(`(function () {
		var all = Promise.all.bind(Promise), apply = Reflect.apply
		return function (handlers, args) {
			var results = []
			for (var i = 0; i < handlers.length; i++) results[i] = apply(handlers[i], undefined, args)
			return all(results)
		}
	})()`)
	if err != nil {
		return err
	}
	r.dispatchAll, _ = goja.AssertFunction(dispatch)
	r.handlers = handlerTable{rpc: map[string]goja.Callable{}, events: map[string][]goja.Value{}, rest: map[RouteKey]goja.Callable{}, ws: map[string]*wsHandlers{}}
	if err := r.installGlobals(); err != nil {
		return err
	}
	r.initializing = true
	err = r.slice(nil, r.limits.InitBudget, func() error {
		_, runErr := vm.RunProgram(r.program.prg)
		return runErr
	})
	r.initializing = false
	if err != nil {
		if r.faultErr != nil {
			return NewError(CodeTimeout, "module initialization exceeded its budget")
		}
		return NewError(CodeInvalidParams, "module initialization failed: %s", r.errorFromJS(err).Message)
	}
	r.freezeRegistrations()
	return nil
}

func (r *Runtime) freezeRegistrations() {
	reg := Registrations{RPC: []string{}, Events: []string{}, ExternalREST: []RouteKey{}, ExternalWS: []string{}, OnStart: r.handlers.start != nil}
	for name := range r.handlers.rpc {
		reg.RPC = append(reg.RPC, name)
	}
	for topic := range r.handlers.events {
		reg.Events = append(reg.Events, topic)
	}
	for key := range r.handlers.rest {
		reg.ExternalREST = append(reg.ExternalREST, key)
	}
	for path := range r.handlers.ws {
		reg.ExternalWS = append(reg.ExternalWS, path)
	}
	sortStrings(reg.RPC)
	sortStrings(reg.Events)
	sortStrings(reg.ExternalWS)
	sortRoutes(reg.ExternalREST)
	r.registrations = reg
}

func (r *Runtime) runStart() {
	if r.handlers.start == nil || r.skipStart {
		return
	}
	exec := r.newExecution(ExecutionBackground, "start", "", r.backgroundChannel(), "", time.Now().Add(r.limits.CallTimeout))
	start := r.handlers.start
	r.runHandler(exec, start, func() ([]goja.Value, error) { return []goja.Value{r.makeContext(exec, nil)}, nil }, nil, nil, nil)
}

// backgroundChannel is the natural channel of background work: the owner
// channel of a channel instance, none for a world instance.
func (r *Runtime) backgroundChannel() string {
	if r.instance.Scope == "channel" {
		return r.instance.OwnerChannelID
	}
	return ""
}

func (r *Runtime) newExecution(kind ExecutionKind, source, userID, channelID, lease string, deadline time.Time) *Execution {
	return r.executionWithParent(r.baseCtx, kind, source, userID, channelID, lease, deadline)
}

func (r *Runtime) executionWithParent(parent context.Context, kind ExecutionKind, source, userID, channelID, lease string, deadline time.Time) *Execution {
	deadlineCtx, cancelDeadline := context.WithDeadline(parent, deadline)
	ctx, cancelCause := context.WithCancelCause(deadlineCtx)
	exec := &Execution{
		info: ExecutionInfo{ID: newExecutionID(), Kind: kind, Source: source, UserID: userID, ChannelID: channelID, Lease: lease, Deadline: deadline},
		ctx:  ctx,
	}
	exec.cancel = func(cause error) {
		cancelCause(cause)
		cancelDeadline()
	}
	context.AfterFunc(ctx, r.signalWake)
	return exec
}

// Only time outside JS replenishes the reserve. Consecutive expensive slices
// cannot each claim a fresh burst, even when issued by different sessions.
type sliceBurst struct {
	spent time.Duration
	end   time.Time
}

func (b *sliceBurst) available(now time.Time, capacity time.Duration) time.Duration {
	if !b.end.IsZero() {
		b.spent = max(0, b.spent-now.Sub(b.end)/4)
	}
	return capacity - b.spent
}

func (b *sliceBurst) charge(start, end time.Time, limits Limits) {
	extra := max(0, end.Sub(start)-limits.SliceBudget)
	b.spent += min(extra, limits.SliceBurst-b.spent)
	b.end = end
}

// slice runs fn as one continuous JS execution under budget. Promise jobs
// queued by fn run before it returns, each resumed with its own execution.
func (r *Runtime) slice(exec *Execution, budget time.Duration, fn func() error) (err error) {
	if r.inSlice {
		previous := r.current
		r.current = exec
		defer func() { r.current = previous }()
		return fn()
	}
	started := time.Now()
	if !r.initializing && r.limits.SliceBurst > 0 {
		budget += r.burst.available(started, r.limits.SliceBurst)
		defer func() { r.burst.charge(started, time.Now(), r.limits) }()
	}
	if exec != nil {
		budget = min(budget, time.Until(exec.info.Deadline))
		if budget <= 0 {
			return NewError(CodeTimeout, "execution deadline exceeded")
		}
	}
	r.inSlice = true
	previous := r.current
	r.current = exec
	r.intMu.Lock()
	r.sliceSeq++
	seq := r.sliceSeq
	r.sliceActive = true
	r.intMu.Unlock()
	r.sliceTimer = time.AfterFunc(budget, func() {
		r.intMu.Lock()
		if r.sliceActive && r.sliceSeq == seq {
			r.vm.Interrupt(errSliceBudget)
		}
		r.intMu.Unlock()
	})
	defer func() {
		r.sliceTimer.Stop()
		r.intMu.Lock()
		r.sliceActive = false
		r.intMu.Unlock()
		r.vm.ClearInterrupt()
		r.current = previous
		r.trackStack = r.trackStack[:0]
		r.inSlice = false
		if recovered := recover(); recovered != nil {
			r.host.Log(exec, "error", fmt.Sprintf("channel app runtime panic: %v", recovered))
			r.faultErr = &Error{Code: CodeInternal, Message: "runtime fault"}
			err = r.faultErr
		}
	}()
	err = fn()
	if err != nil && r.faultErr == nil {
		var interrupted *goja.InterruptedError
		var overflow *goja.StackOverflowError
		switch {
		case errors.As(err, &interrupted):
			if cause, ok := interrupted.Value().(*Error); ok {
				r.faultErr = cause
			} else {
				r.faultErr = errSliceBudget
			}
		case errors.As(err, &overflow):
			r.faultErr = &Error{Code: CodeAppError, Message: "maximum call stack size exceeded"}
		}
	}
	return err
}

// runHandler starts one execution. A promise result suspends it until the
// promise settles, the deadline passes or the caller goes away.
func (r *Runtime) runHandler(exec *Execution, fn goja.Callable, makeArgs func() ([]goja.Value, error), respond func(json.RawMessage, *Error), callerCtx context.Context, onSettle func(*Error)) {
	var promise *goja.Promise
	var raw json.RawMessage
	var failure *Error
	err := r.slice(exec, r.limits.SliceBudget, func() error {
		args, err := makeArgs()
		if err != nil {
			return err
		}
		value, err := fn(goja.Undefined(), args...)
		if err != nil {
			failure = r.errorFromJS(err)
			return nil
		}
		if p := asPromise(value); p != nil {
			promise = p
			return nil
		}
		raw, failure = r.toJSON(value)
		return nil
	})
	if err != nil && failure == nil {
		failure = r.errorFromJS(err)
	}
	if r.faultErr != nil {
		failure = r.faultErr
	}
	if promise != nil && failure == nil {
		r.pending[exec] = &pendingExec{exec: exec, promise: promise, respond: respond, callerCtx: callerCtx, onSettle: onSettle}
		if callerCtx != nil {
			context.AfterFunc(callerCtx, r.signalWake)
		}
		return
	}
	r.finish(exec, raw, failure, respond, onSettle)
}

func (r *Runtime) finish(exec *Execution, raw json.RawMessage, failure *Error, respond func(json.RawMessage, *Error), onSettle func(*Error)) {
	if failure == nil && !time.Now().Before(exec.info.Deadline) {
		failure = NewError(CodeTimeout, "execution deadline exceeded")
	}
	delete(r.pending, exec)
	exec.end(errors.New("execution finished"))
	if respond != nil {
		respond(raw, failure)
	} else if failure != nil && failure.Code != CodeContextChanged {
		r.host.Log(exec, "error", fmt.Sprintf("%s handler failed: %s", exec.info.Source, failure.Error()))
	}
	if onSettle != nil {
		onSettle(failure)
	}
}

func asPromise(value goja.Value) *goja.Promise {
	object, ok := value.(*goja.Object)
	if !ok {
		return nil
	}
	promise, _ := object.Export().(*goja.Promise)
	return promise
}

func (r *Runtime) checkPending() {
	for exec, item := range r.pending {
		if r.faultErr != nil {
			return
		}
		switch {
		case item.promise.State() != goja.PromiseStatePending:
			var raw json.RawMessage
			var failure *Error
			_ = r.slice(exec, r.limits.SliceBudget, func() error {
				if item.promise.State() == goja.PromiseStateFulfilled {
					raw, failure = r.toJSON(item.promise.Result())
				} else {
					failure = r.errorFromValue(item.promise.Result())
				}
				return nil
			})
			if r.faultErr != nil {
				failure = r.faultErr
			}
			r.finish(exec, raw, failure, item.respond, item.onSettle)
		case exec.ctx.Err() != nil:
			cause := context.Cause(exec.ctx)
			if errors.Is(cause, context.DeadlineExceeded) || errors.Is(exec.ctx.Err(), context.DeadlineExceeded) {
				r.finish(exec, nil, NewError(CodeTimeout, "execution deadline exceeded"), item.respond, item.onSettle)
			} else {
				r.finish(exec, nil, AsError(cause), item.respond, item.onSettle)
			}
		case item.callerCtx != nil && item.callerCtx.Err() != nil:
			r.finish(exec, nil, AsError(item.callerCtx.Err()), item.respond, item.onSettle)
		}
	}
}

func (r *Runtime) pendingFull(realtime bool) bool {
	count := 0
	for exec := range r.pending {
		if (exec.info.Source == TargetRealtime) == realtime {
			count++
		}
	}
	if realtime {
		return count >= min(12, r.limits.MaxPending)
	}
	return count >= r.limits.MaxPending
}

func (r *Runtime) startInvocation(job *invocationJob) {
	respond := func(raw json.RawMessage, failure *Error) {
		job.result <- invocationResult{value: raw, err: failure}
	}
	if job.ctx.Err() != nil || !time.Now().Before(job.deadline) {
		respond(nil, NewError(CodeTimeout, "execution expired before it started"))
		return
	}
	if r.pendingFull(job.inv.Target.Type == TargetRealtime) {
		respond(nil, NewError(CodeRuntimeBusy, "too many suspended executions"))
		return
	}
	inv := job.inv
	var fn goja.Callable
	var extra map[string]goja.Value
	source := inv.Target.Type
	switch inv.Target.Type {
	case TargetRealtime:
		fn = r.handlers.realtime
	case TargetStateRead:
		fn = r.handlers.stateRead
	case TargetRPC:
		fn = r.handlers.rpc[inv.Target.Name]
	case TargetEvent:
		if handlers := r.handlers.events[inv.Target.Name]; len(handlers) > 0 {
			fn = r.eventDispatcher(handlers)
		}
	case TargetExternalREST:
		fn = r.handlers.rest[RouteKey{Method: strings.ToUpper(inv.Target.Method), Path: inv.Target.Path}]
	case TargetExternalWS:
		if handlers := r.handlers.ws[inv.Target.Path]; handlers != nil {
			switch inv.Target.Name {
			case ExternalWSOpen:
				fn = handlers.open
			case ExternalWSMessage:
				fn = handlers.message
			case ExternalWSClose:
				fn = handlers.close
			}
		}
	}
	if fn == nil {
		respond(nil, NewError(CodeNotFound, "no handler registered for %s", inv.Target.Type))
		return
	}
	if (inv.Target.Type == TargetExternalREST || inv.Target.Type == TargetExternalWS) && inv.Kind != ExecutionExternal {
		respond(nil, NewError(CodeInvalidParams, "external handlers only run external executions"))
		return
	}
	channelID := inv.ChannelID
	if inv.Kind != ExecutionForeground && channelID == "" {
		channelID = r.backgroundChannel()
	}
	var onSettle func(*Error)
	parent := r.baseCtx
	if inv.Kind == ExecutionExternal || inv.Kind == ExecutionDelegated {
		// A delegated execution never outlives the call that started it: when
		// the caller's execution, connection or MCP request ends, so does it.
		parent = job.ctx
	}
	exec := r.executionWithParent(parent, inv.Kind, source, inv.UserID, channelID, inv.Lease, job.deadline)
	if (inv.Kind == ExecutionForeground || inv.Kind == ExecutionDelegated) && inv.Permissions != nil {
		snapshot := *inv.Permissions
		exec.permissions = &snapshot
	}
	if inv.Kind == ExecutionDelegated {
		caller := *inv.Caller
		exec.info.Caller = &caller
		exec.info.ReadOnly = inv.ReadOnly
		exec.info.RequestID = truncate(inv.RequestID, 128)
		exec.info.Source = "interop"
		stop := context.AfterFunc(r.baseCtx, func() { exec.end(context.Cause(r.baseCtx)) })
		onSettle = func(*Error) { stop() }
	}
	if inv.Kind == ExecutionExternal {
		// External credentials can be revoked mid-execution (token reset):
		// end the execution at once so its later Host calls are rejected.
		stop := context.AfterFunc(r.baseCtx, func() { exec.end(context.Cause(r.baseCtx)) })
		onSettle = func(*Error) { stop() }
	}
	if inv.Target.Type == TargetExternalWS {
		extra = map[string]goja.Value{}
	}
	input := inv.Input
	r.runHandler(exec, fn, func() ([]goja.Value, error) {
		value, err := r.fromJSON(input)
		if err != nil {
			return nil, err
		}
		if extra != nil {
			extra["connection"] = r.externalConnection(value)
		}
		return []goja.Value{r.makeContext(exec, extra), value}, nil
	}, respond, job.ctx, onSettle)
}

// eventDispatcher runs every handler of a topic within one execution and
// resolves once all of them settle.
func (r *Runtime) eventDispatcher(handlers []goja.Value) goja.Callable {
	if len(handlers) == 1 {
		fn, _ := goja.AssertFunction(handlers[0])
		return fn
	}
	list := make([]any, len(handlers))
	for index, handler := range handlers {
		list[index] = handler
	}
	return func(_ goja.Value, args ...goja.Value) (goja.Value, error) {
		values := make([]any, len(args))
		for index, arg := range args {
			values[index] = arg
		}
		return r.dispatchAll(goja.Undefined(), r.vm.NewArray(list...), r.vm.NewArray(values...))
	}
}

func (r *Runtime) drainInbox() {
	r.in.mu.Lock()
	completions := r.in.completions
	r.in.completions = nil
	fired := r.in.timers
	r.in.timers = map[int64]struct{}{}
	events := r.in.socketEvents
	r.in.socketEvents = nil
	for _, event := range events {
		r.in.socketQueued[event.id]--
	}
	r.in.mu.Unlock()
	for _, completion := range completions {
		if r.faultErr != nil {
			return
		}
		r.completeOp(completion)
	}
	for id := range fired {
		if r.faultErr != nil {
			return
		}
		r.fireTimer(id)
	}
	for _, delivery := range events {
		if r.faultErr != nil {
			return
		}
		r.socketEvent(delivery)
	}
}

func (r *Runtime) postCompletion(completion opCompletion) {
	r.in.mu.Lock()
	r.in.completions = append(r.in.completions, completion)
	r.in.mu.Unlock()
	r.signalWake()
}

func (r *Runtime) completeOp(completion opCompletion) {
	op, ok := r.ops[completion.id]
	if !ok {
		return
	}
	delete(r.ops, completion.id)
	if completion.connect {
		r.completeConnect(op, completion)
		return
	}
	_ = r.slice(nil, r.limits.SliceBudget, func() error {
		if !op.exec.Alive() {
			return op.reject(r.jsError(NewError(CodeSessionExpired, "execution has ended")))
		}
		if completion.err != nil {
			return op.reject(r.jsError(AsError(completion.err)))
		}
		value, err := r.fromJSON(completion.result)
		if err != nil {
			return op.reject(r.jsError(NewError(CodeInternal, "host returned invalid JSON")))
		}
		return op.resolve(value)
	})
}

func (r *Runtime) shutdown(cause *Error, state State) {
	r.stopping = true
	r.state.Store(StateDraining)
	r.closeErr.Store(cause)
	for exec, item := range r.pending {
		r.finish(exec, nil, cause, item.respond, item.onSettle)
	}
	for {
		select {
		case job := <-r.jobs:
			job.result <- invocationResult{err: cause}
			continue
		default:
		}
		break
	}
	for id, timer := range r.timers {
		timer.timer.Stop()
		delete(r.timers, id)
	}
	for id, socket := range r.sockets {
		if socket.socket != nil {
			go func(s Socket) { _ = s.Close(1001, "runtime stopped") }(socket.socket)
		}
		delete(r.sockets, id)
	}
	r.baseCancel(cause)
	r.publishCounters()
	r.state.Store(state)
}

// ---- value conversion ----

func (r *Runtime) toJSON(value goja.Value) (json.RawMessage, *Error) {
	if value == nil || goja.IsUndefined(value) {
		return json.RawMessage("null"), nil
	}
	out, err := r.jsonStringify(goja.Undefined(), value)
	if err != nil {
		if r.isFatal(err) {
			return nil, r.faultErr
		}
		return nil, NewError(CodeInvalidParams, "value is not JSON serializable")
	}
	if out == nil || goja.IsUndefined(out) {
		return json.RawMessage("null"), nil
	}
	text := out.String()
	if len(text) > r.limits.MaxPayloadBytes {
		return nil, NewError(CodePayloadTooLarge, "value exceeds %d bytes", r.limits.MaxPayloadBytes)
	}
	return json.RawMessage(text), nil
}

func (r *Runtime) fromJSON(raw json.RawMessage) (goja.Value, error) {
	if len(raw) == 0 {
		return goja.Undefined(), nil
	}
	return r.jsonParse(goja.Undefined(), r.vm.ToValue(string(raw)))
}

func (r *Runtime) isFatal(err error) bool {
	var interrupted *goja.InterruptedError
	var overflow *goja.StackOverflowError
	if errors.As(err, &interrupted) || errors.As(err, &overflow) {
		if r.faultErr == nil {
			r.faultErr = errSliceBudget
		}
		return true
	}
	return false
}

func (r *Runtime) errorFromJS(err error) *Error {
	if err == nil {
		return nil
	}
	// An interrupt or stack overflow faults the runtime even when the caller
	// turns the error into a handler result.
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		cause, ok := interrupted.Value().(*Error)
		if !ok {
			cause = errSliceBudget
		}
		if r.faultErr == nil {
			r.faultErr = cause
		}
		return cause
	}
	var overflow *goja.StackOverflowError
	if errors.As(err, &overflow) {
		if r.faultErr == nil {
			r.faultErr = &Error{Code: CodeAppError, Message: "maximum call stack size exceeded"}
		}
		return r.faultErr
	}
	var exception *goja.Exception
	if errors.As(err, &exception) {
		return r.errorFromValue(exception.Value())
	}
	return AsError(err)
}

// errorFromValue keeps a script error's public code (or a host error passed
// through) and turns everything else into APP_ERROR with its message.
func (r *Runtime) errorFromValue(value goja.Value) *Error {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return &Error{Code: CodeAppError, Message: "script rejected without a reason"}
	}
	object, ok := value.(*goja.Object)
	if !ok {
		return &Error{Code: CodeAppError, Message: truncate(value.String(), 512)}
	}
	code := ""
	if raw := object.Get("code"); raw != nil && !goja.IsUndefined(raw) {
		code = raw.String()
	}
	message := ""
	if raw := object.Get("message"); raw != nil && !goja.IsUndefined(raw) {
		message = raw.String()
	} else {
		message = value.String()
	}
	result := &Error{Code: CodeAppError, Message: truncate(message, 512)}
	if isPublicErrorCode(code) {
		result.Code = code
		if raw := object.Get("details"); raw != nil && !goja.IsUndefined(raw) && !goja.IsNull(raw) {
			if details, failure := r.toJSON(raw); failure == nil && len(details) <= 4096 {
				result.Details = details
			}
		}
	}
	return result
}

func (r *Runtime) jsError(failure *Error) goja.Value {
	constructor, ok := goja.AssertConstructor(r.errorCtor)
	var object *goja.Object
	if ok {
		object, _ = constructor(nil, r.vm.ToValue(failure.Message))
	}
	if object == nil {
		object = r.vm.NewObject()
		_ = object.Set("message", failure.Message)
	}
	_ = object.Set("name", "SealChatError")
	_ = object.Set("code", failure.Code)
	if failure.Details != nil {
		if raw, err := json.Marshal(failure.Details); err == nil {
			if value, err := r.fromJSON(raw); err == nil {
				_ = object.Set("details", value)
			}
		}
	}
	return object
}

func (r *Runtime) throw(failure *Error) {
	panic(r.jsError(failure))
}

// makeContext is the read-only projection handed to handlers. It is data,
// not an authorization token: hosts authorize with the execution record.
func (r *Runtime) makeContext(exec *Execution, extra map[string]goja.Value) goja.Value {
	if exec == nil {
		return goja.Null()
	}
	info := exec.info
	object := r.vm.NewObject()
	_ = object.Set("executionId", info.ID)
	_ = object.Set("kind", string(info.Kind))
	_ = object.Set("source", info.Source)
	if info.ChannelID != "" {
		_ = object.Set("channelId", info.ChannelID)
	} else {
		_ = object.Set("channelId", goja.Null())
	}
	if (info.Kind == ExecutionForeground || info.Kind == ExecutionDelegated) && info.UserID != "" {
		user := r.vm.NewObject()
		_ = user.Set("id", info.UserID)
		if p := exec.permissions; p != nil {
			_ = user.Set("worldRole", p.WorldRole)
			_ = user.Set("canManageWorld", p.CanManageWorld)
			_ = user.Set("canManageChannel", p.CanManageChannel)
			_ = user.Set("canSendMessage", p.CanSendMessage)
		}
		r.freezeValue(user)
		_ = object.Set("executionUser", user)
	} else {
		_ = object.Set("executionUser", goja.Null())
	}
	instance := r.vm.NewObject()
	_ = instance.Set("id", r.instance.InstanceID)
	_ = instance.Set("appId", r.instance.AppID)
	_ = instance.Set("scope", r.instance.Scope)
	_ = instance.Set("worldId", r.instance.WorldID)
	if r.instance.OwnerChannelID != "" {
		_ = instance.Set("ownerChannelId", r.instance.OwnerChannelID)
	} else {
		_ = instance.Set("ownerChannelId", goja.Null())
	}
	_ = instance.Set("generation", r.instance.Generation)
	r.freezeValue(instance)
	_ = object.Set("instance", instance)
	_ = object.Set("deadline", info.Deadline.UnixMilli())
	if info.Kind == ExecutionDelegated && info.Caller != nil {
		caller := r.vm.NewObject()
		_ = caller.Set("type", info.Caller.Type)
		// Fixed key order: scripts may serialize ctx.caller.
		for _, field := range [...]struct{ key, value string }{
			{"appId", info.Caller.AppID}, {"instanceId", info.Caller.InstanceID}, {"channelId", info.Caller.ChannelID},
		} {
			if field.value != "" {
				_ = caller.Set(field.key, field.value)
			} else {
				_ = caller.Set(field.key, goja.Null())
			}
		}
		r.freezeValue(caller)
		_ = object.Set("caller", caller)
		_ = object.Set("readOnly", info.ReadOnly)
		_ = object.Set("requestId", info.RequestID)
		_ = object.Set("worldId", r.instance.WorldID)
		_ = object.Set("instanceId", r.instance.InstanceID)
	}
	for key, value := range extra {
		_ = object.Set(key, value)
	}
	r.freezeValue(object)
	return object
}

func (r *Runtime) freezeValue(value goja.Value) {
	_, _ = r.freeze(goja.Undefined(), value)
}

// ---- timers ----

func (r *Runtime) setTimer(call goja.FunctionCall, repeat bool) goja.Value {
	if r.initializing {
		r.throw(NewError(CodeNotSupported, "timers cannot start during module initialization"))
	}
	if r.current != nil && r.current.info.ReadOnly {
		r.throw(NewError(CodeReadOnly, "read-only executions cannot schedule deferred work"))
	}
	fn, ok := goja.AssertFunction(call.Argument(0))
	if !ok {
		r.throw(NewError(CodeInvalidParams, "timer callback must be a function"))
	}
	if len(r.timers) >= r.limits.MaxTimers {
		r.throw(NewError(CodeRuntimeBusy, "too many timers"))
	}
	delay := time.Duration(call.Argument(1).ToInteger()) * time.Millisecond
	minimum := time.Millisecond
	if repeat {
		minimum = 10 * time.Millisecond
	}
	if delay < minimum {
		delay = minimum
	}
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	r.nextTimer++
	id := r.nextTimer
	item := &jsTimer{id: id, fn: fn, args: append([]goja.Value(nil), call.Arguments[min(2, len(call.Arguments)):]...)}
	if repeat {
		item.interval = delay
	}
	item.timer = time.AfterFunc(delay, func() { r.postTimer(id) })
	r.timers[id] = item
	return r.vm.ToValue(id)
}

func (r *Runtime) clearTimer(call goja.FunctionCall) goja.Value {
	if r.current != nil && r.current.info.ReadOnly {
		r.throw(NewError(CodeReadOnly, "read-only executions cannot cancel timers"))
	}
	id := call.Argument(0).ToInteger()
	if item, ok := r.timers[id]; ok {
		item.timer.Stop()
		delete(r.timers, id)
	}
	return goja.Undefined()
}

func (r *Runtime) postTimer(id int64) {
	r.in.mu.Lock()
	r.in.timers[id] = struct{}{}
	r.in.mu.Unlock()
	r.signalWake()
}

// fireTimer runs a callback as a new background execution. It never
// inherits the identity of the execution that created the timer. An
// interval whose previous tick is still pending coalesces into one rerun.
func (r *Runtime) fireTimer(id int64) {
	item, ok := r.timers[id]
	if !ok {
		return
	}
	if item.interval > 0 {
		item.timer.Reset(item.interval)
		if item.running {
			item.again = true
			return
		}
	} else {
		delete(r.timers, id)
	}
	if r.pendingFull(false) {
		if item.interval > 0 {
			item.again = true
		} else {
			r.timers[id] = item
			item.timer.Reset(10 * time.Millisecond)
		}
		return
	}
	item.running = true
	exec := r.newExecution(ExecutionBackground, "timer", "", r.backgroundChannel(), "", time.Now().Add(r.limits.CallTimeout))
	r.runHandler(exec, item.fn, func() ([]goja.Value, error) { return item.args, nil }, nil, nil, func(*Error) {
		item.running = false
		if item.again {
			item.again = false
			if _, live := r.timers[id]; live {
				r.postTimer(id)
			}
		}
	})
}

// ---- outbound sockets ----

func (r *Runtime) connectSocket(call goja.FunctionCall) goja.Value {
	promise, resolve, reject := r.vm.NewPromise()
	fail := func(failure *Error) goja.Value {
		_ = reject(r.jsError(failure))
		return r.vm.ToValue(promise)
	}
	exec := r.current
	switch {
	case r.initializing:
		return fail(NewError(CodeNotSupported, "network is unavailable during module initialization"))
	case exec == nil:
		return fail(NewError(CodeContextChanged, "no active execution"))
	case exec.info.ReadOnly:
		return fail(NewError(CodeReadOnly, "read-only executions cannot open sockets"))
	case !exec.Alive():
		return fail(NewError(CodeSessionExpired, "execution has ended"))
	case len(r.sockets) >= r.limits.MaxSockets:
		return fail(NewError(CodeRuntimeBusy, "too many sockets"))
	}
	options, _ := call.Argument(1).(*goja.Object)
	var onMessage, onClose goja.Callable
	args := r.vm.NewObject()
	_ = args.Set("url", call.Argument(0))
	if options != nil {
		onMessage, _ = goja.AssertFunction(options.Get("onMessage"))
		onClose, _ = goja.AssertFunction(options.Get("onClose"))
		if protocols := options.Get("protocols"); protocols != nil {
			_ = args.Set("protocols", protocols)
		}
		if headers := options.Get("headers"); headers != nil {
			_ = args.Set("headers", headers)
		}
	}
	raw, failure := r.toJSON(args)
	if failure != nil {
		return fail(failure)
	}
	select {
	case r.hostSem <- struct{}{}:
	default:
		return fail(NewError(CodeRuntimeBusy, "too many host operations"))
	}
	r.nextSocket++
	socketID := r.nextSocket
	r.sockets[socketID] = &jsSocket{id: socketID, onMessage: onMessage, onClose: onClose}
	r.nextOp++
	opID := r.nextOp
	r.ops[opID] = &pendingOp{exec: exec, resolve: resolve, reject: reject, socket: socketID}
	deliver := func(event SocketEvent) { r.deliverSocket(socketID, event) }
	go func() {
		socket, err := r.host.Connect(exec.ctx, exec, raw, deliver)
		<-r.hostSem
		r.postCompletion(opCompletion{id: opID, err: err, socket: socket, connect: true})
	}()
	return r.vm.ToValue(promise)
}

func (r *Runtime) deliverSocket(id int64, event SocketEvent) {
	r.in.mu.Lock()
	if r.in.socketQueued == nil {
		r.in.socketQueued = map[int64]int{}
	}
	overflow := event.Type == SocketEventMessage && r.in.socketQueued[id] >= r.limits.SocketQueue
	if !overflow {
		r.in.socketQueued[id]++
		r.in.socketEvents = append(r.in.socketEvents, socketDelivery{id: id, event: event})
	}
	r.in.mu.Unlock()
	if overflow {
		r.in.mu.Lock()
		r.in.socketQueued[id]++
		r.in.socketEvents = append(r.in.socketEvents, socketDelivery{id: id, event: SocketEvent{Type: "overflow"}})
		r.in.mu.Unlock()
	}
	r.signalWake()
}

func (r *Runtime) completeConnect(op *pendingOp, completion opCompletion) {
	item := r.sockets[op.socket]
	if item == nil || r.stopping {
		if completion.socket != nil {
			go func(s Socket) { _ = s.Close(1001, "runtime stopped") }(completion.socket)
		}
		return
	}
	if completion.err != nil || completion.socket == nil {
		delete(r.sockets, op.socket)
		failure := AsError(completion.err)
		if failure == nil {
			failure = NewError(CodeInternal, "socket unavailable")
		}
		_ = r.slice(nil, r.limits.SliceBudget, func() error { return op.reject(r.jsError(failure)) })
		return
	}
	item.socket = completion.socket
	_ = r.slice(nil, r.limits.SliceBudget, func() error {
		if !op.exec.Alive() {
			item.closed = true
			go func(s Socket) { _ = s.Close(1000, "execution ended") }(completion.socket)
			delete(r.sockets, op.socket)
			return op.reject(r.jsError(NewError(CodeSessionExpired, "execution has ended")))
		}
		return op.resolve(r.socketHandle(item))
	})
	backlog := item.backlog
	item.backlog = nil
	for _, event := range backlog {
		r.socketEvent(socketDelivery{id: item.id, event: event})
	}
}

func (r *Runtime) socketHandle(item *jsSocket) goja.Value {
	handle := r.vm.NewObject()
	_ = handle.Set("id", item.id)
	_ = handle.Set("send", func(call goja.FunctionCall) goja.Value {
		promise, resolve, reject := r.vm.NewPromise()
		exec := r.current
		if item.closed || item.socket == nil || exec == nil || !exec.Alive() {
			_ = reject(r.jsError(NewError(CodeSessionExpired, "socket or execution is closed")))
			return r.vm.ToValue(promise)
		}
		if exec.info.ReadOnly {
			_ = reject(r.jsError(NewError(CodeReadOnly, "read-only executions cannot send socket frames")))
			return r.vm.ToValue(promise)
		}
		data := call.Argument(0).String()
		if len(data) > r.limits.MaxPayloadBytes {
			_ = reject(r.jsError(NewError(CodePayloadTooLarge, "frame exceeds %d bytes", r.limits.MaxPayloadBytes)))
			return r.vm.ToValue(promise)
		}
		select {
		case r.hostSem <- struct{}{}:
		default:
			_ = reject(r.jsError(NewError(CodeRuntimeBusy, "too many host operations")))
			return r.vm.ToValue(promise)
		}
		r.nextOp++
		opID := r.nextOp
		r.ops[opID] = &pendingOp{exec: exec, resolve: resolve, reject: reject}
		socket := item.socket
		go func() {
			err := socket.Send(exec.ctx, data)
			<-r.hostSem
			r.postCompletion(opCompletion{id: opID, err: err, result: json.RawMessage("null")})
		}()
		return r.vm.ToValue(promise)
	})
	_ = handle.Set("close", func(call goja.FunctionCall) goja.Value {
		if r.current != nil && r.current.info.ReadOnly {
			r.throw(NewError(CodeReadOnly, "read-only executions cannot close sockets"))
		}
		if !item.closed && item.socket != nil {
			item.closed = true
			code := int(call.Argument(0).ToInteger())
			if code == 0 {
				code = 1000
			}
			reason := truncate(call.Argument(1).String(), 120)
			if goja.IsUndefined(call.Argument(1)) {
				reason = ""
			}
			socket := item.socket
			go func() { _ = socket.Close(code, reason) }()
		}
		return goja.Undefined()
	})
	r.freezeValue(handle)
	return handle
}

// socketEvent turns each inbound frame into a new background execution.
func (r *Runtime) socketEvent(delivery socketDelivery) {
	item, ok := r.sockets[delivery.id]
	if !ok {
		return
	}
	if item.socket == nil {
		item.backlog = append(item.backlog, delivery.event)
		return
	}
	event := delivery.event
	if event.Type == "overflow" {
		if !item.closed {
			item.closed = true
			socket := item.socket
			go func() { _ = socket.Close(1008, "receive queue overflow") }()
		}
		return
	}
	var fn goja.Callable
	var arg goja.Value
	switch event.Type {
	case SocketEventMessage:
		if item.closed {
			return
		}
		fn, arg = item.onMessage, r.vm.ToValue(event.Data)
	case SocketEventClose:
		delete(r.sockets, item.id)
		item.closed = true
		fn = item.onClose
		info := r.vm.NewObject()
		_ = info.Set("code", event.Code)
		_ = info.Set("reason", event.Reason)
		arg = info
	default:
		return
	}
	if fn == nil {
		return
	}
	if r.pendingFull(false) {
		r.host.Log(nil, "warn", "socket event dropped: runtime busy")
		return
	}
	exec := r.newExecution(ExecutionBackground, "socket", "", r.backgroundChannel(), "", time.Now().Add(r.limits.CallTimeout))
	r.runHandler(exec, fn, func() ([]goja.Value, error) { return []goja.Value{r.makeContext(exec, nil), arg}, nil }, nil, nil, nil)
}

// externalConnection exposes send/close for one gateway WebSocket. Frames go
// through the Host, which owns the actual connection.
func (r *Runtime) externalConnection(input goja.Value) goja.Value {
	connectionID := ""
	if object, ok := input.(*goja.Object); ok {
		if value := object.Get("connectionId"); value != nil && !goja.IsUndefined(value) {
			connectionID = value.String()
		}
	}
	connection := r.vm.NewObject()
	_ = connection.Set("id", connectionID)
	_ = connection.Set("send", r.hostOp(OpExternalWSSend, func(call goja.FunctionCall) (goja.Value, error) {
		args := r.vm.NewObject()
		_ = args.Set("connectionId", connectionID)
		_ = args.Set("data", call.Argument(0))
		return args, nil
	}))
	_ = connection.Set("close", r.hostOp(OpExternalWSClose, func(call goja.FunctionCall) (goja.Value, error) {
		args := r.vm.NewObject()
		_ = args.Set("connectionId", connectionID)
		_ = args.Set("code", call.Argument(0))
		_ = args.Set("reason", call.Argument(1))
		return args, nil
	}))
	r.freezeValue(connection)
	return connection
}
