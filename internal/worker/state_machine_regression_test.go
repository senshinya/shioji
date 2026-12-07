package worker

import (
	"testing"
)

func TestRuntimeEventGateReactivateProvidesFreshDoneChannel(t *testing.T) {
	gate := &runtimeEventGate{done: make(chan struct{})}
	gate.Store(true)

	firstDone := gate.doneChan()
	gate.deactivate()
	select {
	case <-firstDone:
	default:
		t.Fatal("expected first done channel to close on deactivate")
	}
	if gate.Load() {
		t.Fatal("expected gate to be inactive after deactivate")
	}

	gate.reactivate()
	if !gate.Load() {
		t.Fatal("expected gate to be active after reactivate")
	}
	secondDone := gate.doneChan()
	select {
	case <-secondDone:
		t.Fatal("reactivated gate must expose an open done channel")
	default:
	}

	gate.deactivate()
	select {
	case <-secondDone:
	default:
		t.Fatal("expected second done channel to close on subsequent deactivate")
	}
}

func TestHasLiveActiveExecutionDetectsDispatchReservationAndTransition(t *testing.T) {
	s := &Server{
		runtimeStarts:        map[string]*runtimeStart{},
		sessionTransitions:   map[string]*sessionTransition{},
		dispatchReservations: map[string]string{},
		inputReceipts:        map[string]int{"op-1": 1},
	}
	if s.hasLiveActiveExecution("sess-a") {
		t.Fatal("expected idle session to report no live active execution")
	}

	s.dispatchReservations["op-1"] = "sess-a"
	if !s.hasLiveActiveExecution("sess-a") {
		t.Fatal("expected dispatch reservation for sess-a to report live active execution")
	}
	if s.hasLiveActiveExecution("sess-b") {
		t.Fatal("expected unrelated session not to report live active execution")
	}
	delete(s.dispatchReservations, "op-1")

	s.sessionTransitions["sess-a"] = &sessionTransition{done: make(chan struct{})}
	if !s.hasLiveActiveExecution("sess-a") {
		t.Fatal("expected active session transition to report live active execution")
	}
}
