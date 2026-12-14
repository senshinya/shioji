//go:build !android

package transport

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"strings"
	"syscall"
)

const linuxUnit = "shioji-worker.service"
const linuxServiceConfig = `[Unit]
Description=Shioji worker
[Service]
Type=exec
ExecStart="%h/.local/state/shioji/worker/shioji-worker" --managed-service
Restart=on-failure
RestartSec=10
KillMode=mixed
Delegate=yes
UMask=0077
[Install]
WantedBy=default.target
`

func systemctl(ctx context.Context, args ...string) error {
	return exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...).Run()
}

func LinuxRegistration(ctx context.Context, dir, action string) (domain.BackgroundService, error) {
	s := domain.BackgroundService{Format: 1, State: "unavailable", NotStarted: true}
	home, err := os.UserHomeDir()
	if err != nil {
		return s, err
	}
	if dir != filepath.Join(home, ".local/state/shioji/worker") {
		return s, errors.New("仅默认执行服务支持开机启动")
	}
	unit := filepath.Join(home, ".config/systemd/user", linuxUnit)
	if err = systemctl(ctx, "show-environment"); err != nil {
		return s, errors.New("systemd 用户服务不可用，退出登录后执行服务可能停止")
	}
	data, err := os.ReadFile(unit)
	if os.IsNotExist(err) {
		if fragment, check := exec.CommandContext(ctx, "systemctl", "--user", "show", linuxUnit, "-p", "FragmentPath", "--value").Output(); check == nil && len(strings.TrimSpace(string(fragment))) != 0 {
			return s, errors.New("已有其他 systemd 服务使用该名称，保留原设置")
		}
	}
	if err == nil && string(data) != linuxServiceConfig {
		return s, errors.New("已有自定义 systemd 配置，保留原设置")
	}
	if err != nil && !os.IsNotExist(err) {
		return s, err
	}
	exists := err == nil
	s.State = "notRegistered"
	switch action {
	case "unregister":
		if !exists {
			return s, nil
		}
		if err = systemctl(ctx, "disable", linuxUnit); err != nil {
			return s, errors.New("未能取消 Linux 开机启动")
		}
		s.NotStarted = false
		return s, nil
	case "register", "status":
	default:
		return s, errors.New("未知的后台服务操作")
	}
	if action == "status" && (!exists || systemctl(ctx, "is-enabled", "--quiet", linuxUnit) != nil) {
		if !userLingers(ctx) {
			s.Message = "退出登录后执行服务可能停止"
		}
		return s, nil
	}
	if !userLingers(ctx) {
		return s, errors.New("请先为该用户启用 systemd lingering，退出登录后才能保持运行")
	}
	if action == "register" {
		if !exists {
			if err = os.MkdirAll(filepath.Dir(unit), 0700); err != nil {
				return s, err
			}
			f, e := os.OpenFile(unit, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return s, e
			}
			_, e = f.WriteString(linuxServiceConfig)
			ce := f.Close()
			if e != nil {
				return s, e
			}
			if ce != nil {
				return s, ce
			}
		}
		if systemctl(ctx, "daemon-reload") != nil || systemctl(ctx, "enable", "--now", linuxUnit) != nil {
			return s, errors.New("注册 systemd 用户服务失败")
		}
	}
	if err = systemctl(ctx, "is-active", "--quiet", linuxUnit); err != nil {
		return s, errors.New("已登记的 Linux 服务未启动")
	}
	s.State = "enabled"
	s.NotStarted = false
	return s, nil
}

func DisableRuntimeService(ctx context.Context, dir, _ string) (domain.BackgroundService, error) {
	return LinuxRegistration(ctx, dir, "unregister")
}

func startLinuxService(ctx context.Context, dir, binary string) error {
	if err := verifyExecutable(ctx, binary); err != nil {
		return err
	}
	if systemctl(ctx, "show-environment") == nil {
		home, _ := os.UserHomeDir()
		if dir == filepath.Join(home, ".local/state/shioji/worker") && systemctl(ctx, "is-enabled", "--quiet", linuxUnit) == nil {
			data, err := os.ReadFile(filepath.Join(home, ".config/systemd/user", linuxUnit))
			if err != nil || string(data) != linuxServiceConfig {
				return errors.New("已有自定义 systemd 配置，保留原设置")
			}
			return systemctl(ctx, "start", linuxUnit)
		}
		unit := fmt.Sprintf("shioji-demand-%x.service", sha256.Sum256([]byte(dir)))
		if systemctl(ctx, "is-active", "--quiet", unit) == nil {
			return nil
		}
		err := exec.CommandContext(ctx, "systemd-run", "--user", "--collect", "--quiet", "--unit", unit, "--property=Type=exec", "--property=Delegate=yes", "--property=KillMode=mixed", "--property=UMask=0077", "--", binary, "--state-dir", dir).Run()
		if err == nil || systemctl(ctx, "is-active", "--quiet", unit) == nil {
			return nil
		}
		return fmt.Errorf("无法启动 Linux 用户服务: %w", err)
	}
	log, err := os.OpenFile(filepath.Join(dir, "worker.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(binary, "--state-dir", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func startLocalSupervisor(ctx context.Context, dir, binary, _ string, _ *os.File, _ bool) error {
	return startLinuxService(ctx, dir, binary)
}

// Only a standby supervisor checks this. Disabling autostart must never
// interrupt an active worker or let a waiting relay later take over.
func registrationCancelled(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "is-enabled", linuxUnit).Output()
	return err != nil && strings.TrimSpace(string(out)) == "disabled"
}

func userLingers(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "loginctl", "show-user", fmt.Sprint(os.Getuid()), "-p", "Linger", "--value").Output()
	return err == nil && strings.TrimSpace(string(out)) == "yes"
}
