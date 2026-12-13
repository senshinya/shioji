//go:build ios || android

package transport

import (
	"context"
	"errors"

	"shioji/internal/domain"
	"shioji/internal/supervisor"
)

var errLocalWorkerUnsupported = errors.New("当前设备不支持本机执行服务")

type WorkerProcessIdentity struct {
	PID        int      `json:"pid"`
	Sec        int64    `json:"sec"`
	Usec       int32    `json:"usec"`
	UID        uint32   `json:"uid"`
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
}

type LegacyInspection struct {
	Info       domain.LegacyWorkerInfo
	Owner      WorkerProcessIdentity
	SessionIDs []string
}

type RuntimeHostHealth struct {
	NeedsHandoff bool
	Reason       string
	Target       string
	AppHostPath  string
	RunningPID   int
	RunningPath  string
	ExpectedPath string
}

func CheckLocalRuntimeHost(context.Context, string, string) RuntimeHostHealth {
	return RuntimeHostHealth{}
}

func DisableRuntimeService(context.Context, string, string) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errLocalWorkerUnsupported
}

func EnsureDetachedWorker(context.Context, string, string, string, *SSH) error {
	return errLocalWorkerUnsupported
}

func EnsureLocalWorker(context.Context, string, string, string) (WorkerInfo, error) {
	return WorkerInfo{}, errLocalWorkerUnsupported
}

func InspectLegacyWorker(context.Context, string, string) (LegacyInspection, error) {
	return LegacyInspection{}, errLocalWorkerUnsupported
}

func InspectWorker(context.Context, string) (domain.WorkerBuild, error) {
	return domain.WorkerBuild{}, errLocalWorkerUnsupported
}

func PrepareExecutionRuntime(context.Context, string, string) error {
	return errLocalWorkerUnsupported
}

func PrepareWorkerPower(context.Context, string, string) error {
	return errLocalWorkerUnsupported
}

func RuntimeService(context.Context, string, string, bool) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errLocalWorkerUnsupported
}

func StageWorker(context.Context, string, string) (domain.WorkerBuild, error) {
	return domain.WorkerBuild{}, errLocalWorkerUnsupported
}

func StartExecutionRuntime(context.Context, string) error {
	return errLocalWorkerUnsupported
}

func StartRuntimeService(context.Context, string, string) error {
	return errLocalWorkerUnsupported
}

func WaitLocalWorker(context.Context, string) error {
	return errLocalWorkerUnsupported
}

func (s SSH) RuntimeService(context.Context, string, bool) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errLocalWorkerUnsupported
}

func (s SSH) DisableRuntimeService(context.Context, string) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errLocalWorkerUnsupported
}

func (s SSH) WorkerServiceControl(context.Context, string, string, string, string) (supervisor.Operation, error) {
	return supervisor.Operation{}, errLocalWorkerUnsupported
}

func (s SSH) BackgroundStopStatus(context.Context, string, string, string) (domain.BackgroundService, error) {
	return domain.BackgroundService{NotStarted: true}, errLocalWorkerUnsupported
}

func (s SSH) StartLegacyWorkerUpgrade(context.Context, string, string, domain.WorkerReplacement) (supervisor.Operation, error) {
	return supervisor.Operation{}, errLocalWorkerUnsupported
}

func (s SSH) RepairWorkerService(context.Context, string, string, domain.WorkerReplacement) (supervisor.Operation, error) {
	return supervisor.Operation{}, errLocalWorkerUnsupported
}
