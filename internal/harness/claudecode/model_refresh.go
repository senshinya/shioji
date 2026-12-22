package claudecode

import (
	"context"
	"errors"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/modelapi"
)

func subscriptionKey(cli cliAuthStatus, configDir string) string {
	return digestText(cli.Email, cli.OrgID, cli.SubscriptionType, cli.PlanTier, cli.APIProvider, cli.APIKeySource, configDir)
}

func (r *runtime) InitialModelRead() time.Time { return r.modelsRead }

func (r *runtime) CanRefreshModels() bool {
	if !r.opts.CatalogOnly || r.ready.Account == nil {
		return false
	}
	if r.subscription {
		return r.ready.Account.Mode == "account"
	}
	return r.ready.Account.Mode == "api" && r.config.Endpoint != ""
}

func (r *runtime) ProbeModels(ctx context.Context) (harness.ModelUpdate, error) {
	if !r.subscription {
		rows, err := modelapi.Models(ctx, domain.AgentAnthropic, r.config.input())
		if err != nil {
			return harness.ModelUpdate{}, err
		}
		r.mu.Lock()
		caps := r.apiCaps
		r.mu.Unlock()
		caps.Models = rows
		// A list refresh supersedes the default's previously advertised metadata.
		for _, m := range rows {
			if m.ID == r.config.Model {
				caps.DefaultListed = true
				if m.Efforts != nil {
					caps.Efforts, caps.DefaultEffort = m.Efforts, m.DefaultEffort
				}
				if m.ContextWindow > 0 {
					caps.ContextWindow = m.ContextWindow
				}
			}
		}
		models := applyCapabilities(r.ready, r.config, caps, r.sdkCaps).Models
		return harness.ModelUpdate{Models: models, Publish: func() {
			r.mu.Lock()
			r.apiCaps = caps
			r.mu.Unlock()
			saveCapabilitiesCache(r.home, cachedCapabilities{Endpoint: r.config.Endpoint, Model: r.config.Model, RuntimeVersion: r.catalogVersion, API: caps, SDK: r.sdkCaps})
			r.catalogModels.Store(&models)
		}}, nil
	}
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
