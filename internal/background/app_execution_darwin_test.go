package background

import (
	"reflect"
	"shioji/internal/domain"
	"testing"
)

func TestAppExecutionMigrationKeepsPreviousAgentUntilApproval(t *testing.T) {
	var calls []string
	oldRegistered := true
	newState := "requiresApproval"
	manage := func(action, plist string) (domain.BackgroundService, error) {
		calls = append(calls, action+" "+plist)
		if plist == "dev.shioji.app.execution.plist" {
			return domain.BackgroundService{State: newState}, nil
		}
		if action == "unregister" {
			oldRegistered = false
		}
		return domain.BackgroundService{State: "notRegistered"}, nil
	}

	state, err := manageAppExecution("register", manage)
	if err != nil || state.State != "requiresApproval" || !oldRegistered {
		t.Fatalf("pending approval must preserve the previous agent: state=%+v, err=%v, calls=%v", state, err, calls)
	}
	newState = "enabled"
	state, err = manageAppExecution("register", manage)
	if err != nil || state.State != "enabled" || oldRegistered {
		t.Fatalf("approval must complete migration: state=%+v, err=%v, calls=%v", state, err, calls)
	}
	want := []string{
		"register dev.shioji.app.execution.plist",
		"register dev.shioji.app.execution.plist",
		"unregister dev.shioji.app.agent.plist",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("service registration calls = %v, want %v", calls, want)
	}
}
