package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"

	"shioji/internal/domain"
)

type WorkerInfo struct {
	Migration *domain.WorkerMigrationStatus `json:"migration,omitempty"`
	Legacy    *domain.LegacyWorkerInfo      `json:"legacy,omitempty"`
	Build     *domain.WorkerBuild           `json:"build,omitempty"`
	Home      string                        `json:"home"`
	Directory string                        `json:"directory"`
	Worker    string                        `json:"worker"`
	DeviceID  string                        `json:"deviceId"`
	Minor     int                           `json:"minor"`
	Started   bool                          `json:"started"`
}

func StagedWorkerPath(directory, buildID string) (string, error) {
	digest, err := hex.DecodeString(buildID)
	if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != buildID {
		return "", errors.New("执行服务构建标识无效")
	}
	return filepath.Join(directory, "updates", buildID, "shioji-worker"), nil
}
