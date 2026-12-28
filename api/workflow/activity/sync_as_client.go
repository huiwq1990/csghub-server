package activity

import (
	"context"
	"log/slog"

	"opencsg.com/csghub-server/builder/multisync"
)

func (a *Activities) SyncAsClient(ctx context.Context) error {
	// A persisted schedule or an already queued activity may outlive the flag.
	if a.config.Saas || !a.config.MultiSync.Enabled {
		return nil
	}
	setting, err := a.stores.syncClientSetting.First(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "failed to find sync client setting", "error", err)
		return err
	}
	apiDomain := a.config.MultiSync.SaasAPIDomain
	sc := multisync.FromOpenCSG(apiDomain, setting.Token)
	return a.multisync.SyncAsClient(ctx, sc)
}
