package claudecode

import (
	"context"
	"errors"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func subscriptionKey(cli cliAuthStatus, configDir string) string {
	return digestText(cli.Email, cli.OrgID, cli.SubscriptionType, cli.PlanTier, cli.APIProvider, cli.APIKeySource, configDir)
}

func (r *runtime) InitialModelRead() time.Time { return r.modelsRead }

func (r *runtime) CanRefreshModels() bool {
	return r.opts.CatalogOnly && r.subscription && r.ready.Account != nil && r.ready.Account.Mode == "account"
}

func (r *runtime) ProbeModels(ctx context.Context) (harness.ModelUpdate, error) {
	env := buildSubscriptionEnv(r.env, r.configDir, true)
	caps := probeAccountSDK(ctx, r.node, r.sdk, r.binary, env, "modelsOnly")
	if r.accountKey != "" {
		cli, known, err := probeCLIAuthStatus(ctx, r.binary, env)
		if err != nil || !known {
			return harness.ModelUpdate{}, errors.New("无法核对订阅账号")
		}
		if !cli.LoggedIn {
			return harness.ModelUpdate{}, &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, Message: "登录已失效，请重新登录"}
		}
		if subscriptionKey(cli, r.configDir) != r.accountKey {
			return harness.ModelUpdate{}, errors.New("账号或组织已变化，请重新检测")
		}
	}
	return r.subscriptionUpdate(caps)
}

func (r *runtime) subscriptionUpdate(caps sdkCapabilities) (harness.ModelUpdate, error) {
	if !caps.Probed || caps.Models == nil {
		return harness.ModelUpdate{}, errors.New("未读取到完整模型目录")
	}
	if caps.Account != nil && strings.EqualFold(caps.Account.TokenSource, "none") && caps.Account.Email == "" && caps.Account.SubscriptionType == "" {
		return harness.ModelUpdate{}, &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, Message: "登录已失效，请重新登录"}
	}
	account, authenticated := resolveSubscriptionAccount(nil, caps.Account)
	if !authenticated || account.Mode != "account" || account.Identity != r.ready.Account.Identity || account.Identity == "" && r.accountKey == "" {
		return harness.ModelUpdate{}, errors.New("无法确认当前模型所属账号")
	}
	if old := r.sdkCaps.Account; old != nil && old.Organization != caps.Account.Organization {
		return harness.ModelUpdate{}, errors.New("无法确认当前模型所属账号")
	}
	for _, model := range caps.Models {
		if strings.TrimSpace(model.Value) == "" && strings.TrimSpace(model.ResolvedModel) == "" {
			return harness.ModelUpdate{}, errors.New("模型列表包含无效条目")
		}
	}
	models := subscriptionModels(caps.Models)
	return harness.ModelUpdate{Models: models, Publish: func() {
		cached := r.sdkCaps
		cached.Models = caps.Models
		cached.Usage = nil
		saveCapabilitiesCache(r.home, cachedCapabilities{Endpoint: "subscription", AccountKey: r.accountKey, RuntimeVersion: r.catalogVersion, SDK: cached})
		r.catalogModels.Store(&models)
	}}, nil
}
