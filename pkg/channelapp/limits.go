package channelapp

import "time"

const DefaultMaxSourceBytes = 5 << 20

// Limits are per-runtime budgets. Defaults follow the design document and
// are configuration defaults, not performance guarantees.
type Limits struct {
	// SliceBudget is the base allowance for each continuous JS execution.
	SliceBudget time.Duration
	// SliceBurst is shared by all slices on the VM, excluding initialization.
	// A deployment specifying only SliceBudget keeps its old hard limit.
	SliceBurst time.Duration
	// InitBudget bounds module initialization.
	InitBudget time.Duration
	// CallTimeout is the wall-clock budget of one execution including queue
	// time and host I/O, measured from enqueue.
	CallTimeout time.Duration
	// QueueSize bounds invocations waiting for the runtime goroutine.
	QueueSize int
	// MaxPending bounds suspended executions awaiting promises.
	MaxPending int
	// MaxHostIO bounds concurrent host operations.
	MaxHostIO  int
	MaxTimers  int
	MaxSockets int
	// SocketQueue bounds undelivered events per outbound socket.
	SocketQueue int
	// MaxSourceBytes bounds backend/worker.js.
	MaxSourceBytes int
	// MaxPayloadBytes bounds invocation input/result and host op arguments.
	MaxPayloadBytes  int
	MaxCallStackSize int
	MaxLogBytes      int
}

func DefaultLimits() Limits {
	return Limits{
		SliceBudget:      2 * time.Second,
		SliceBurst:       3 * time.Second,
		InitBudget:       2 * time.Second,
		CallTimeout:      30 * time.Second,
		QueueSize:        512,
		MaxPending:       16,
		MaxHostIO:        16,
		MaxTimers:        32,
		MaxSockets:       8,
		SocketQueue:      128,
		MaxSourceBytes:   DefaultMaxSourceBytes,
		MaxPayloadBytes:  128 * 1024,
		MaxCallStackSize: 2048,
		MaxLogBytes:      4096,
	}
}

// Normalized fills omitted or invalid budgets independently, preserving overrides.
func (l Limits) Normalized() Limits {
	d := DefaultLimits()
	if l.SliceBudget <= 0 {
		l.SliceBudget = d.SliceBudget
		if l.SliceBurst <= 0 {
			l.SliceBurst = d.SliceBurst
		}
	}
	if l.SliceBurst < 0 || l.SliceBurst > time.Duration(1<<63-1)-l.SliceBudget {
		l.SliceBurst = 0
	}
	if l.InitBudget <= 0 {
		l.InitBudget = d.InitBudget
	}
	if l.CallTimeout <= 0 {
		l.CallTimeout = d.CallTimeout
	}
	if l.QueueSize <= 0 {
		l.QueueSize = d.QueueSize
	}
	if l.MaxPending <= 0 {
		l.MaxPending = d.MaxPending
	}
	if l.MaxHostIO <= 0 {
		l.MaxHostIO = d.MaxHostIO
	}
	if l.MaxTimers <= 0 {
		l.MaxTimers = d.MaxTimers
	}
	if l.MaxSockets <= 0 {
		l.MaxSockets = d.MaxSockets
	}
	if l.SocketQueue <= 0 {
		l.SocketQueue = d.SocketQueue
	}
	if l.MaxSourceBytes <= 0 {
		l.MaxSourceBytes = d.MaxSourceBytes
	}
	if l.MaxPayloadBytes <= 0 {
		l.MaxPayloadBytes = d.MaxPayloadBytes
	}
	if l.MaxCallStackSize <= 0 {
		l.MaxCallStackSize = d.MaxCallStackSize
	}
	if l.MaxLogBytes <= 0 {
		l.MaxLogBytes = d.MaxLogBytes
	}
	return l
}
