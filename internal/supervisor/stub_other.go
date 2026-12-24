//go:build ios || android

package supervisor

import (
	"context"
	"errors"
	"os"
	"time"

	"shioji/internal/domain"
)

var (
	ErrOwned       = errors.New("execution supervisor already owned")
	errUnsupported = errors.New("当前设备不支持本机执行服务控制")
)

type ExecutionRegistrationPhase string

const (
	RefreshExecutionRegistration ExecutionRegistrationPhase = "refresh"
	RestoreExecutionRegistration ExecutionRegistrationPhase = "register"
	ExecutionRegistrationEnabled ExecutionRegistrationPhase = "enabled"
)

type Operation struct {
	Installation                                             string `json:"installation,omitempty"`
	RetryOf                                                  string `json:"retryOf,omitempty"`
	Legacy                                                   bool
	Input                                                    domain.WorkerReplacement `json:"input"`
	Phase                                                    string                   `json:"phase"`
	Instance, DeviceID, SourceInstance, PreviousBuild, Error string
	ReasonCode                                               string `json:"reasonCode,omitempty"`
	SourcePID                                                int
	SourceSchema, TargetSchema                               int `json:",omitempty"`
	Created                                                  time.Time
	ExpiresAt                                                time.Time                  `json:"expiresAt,omitempty"`
	HostStartDeadline                                        time.Time                  `json:",omitempty"`
	ExecutionRegistration                                    ExecutionRegistrationPhase `json:",omitempty"`
}

func (o Operation) Terminal() bool {
	switch o.Phase {
	case "applied", "rolled-back", "failed", "blocked":
		return true
	}
	return false
}

type Request struct {
	Action, ID, DeviceID, Instance string
	Input                          domain.WorkerReplacement
}

func AcquireLease(string) (*os.File, error) {
	return nil, errUnsupported
}

func BackgroundCall(context.Context, string, Request) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errUnsupported
}

func Call(context.Context, string, Request) (Operation, error) {
	return Operation{}, errUnsupported
}

func CancelLegacy(context.Context, string, string, string) (Operation, error) {
	return Operation{}, errUnsupported
}

func PendingInstallation(string) (Operation, bool, error) {
	return Operation{}, false, errUnsupported
}

func Query(context.Context, string, string) (Operation, error) {
	return Operation{}, errUnsupported
}

func RuntimeHandoffStatus(string, string) (Operation, bool) { return Operation{}, false }

func Measure(string, string, string) func(error) { return func(error) {} }

func RecordProfileReady(string, string, int)                 {}
func LocalUpdateInProgress(string, string) (Operation, bool) { return Operation{}, false }
