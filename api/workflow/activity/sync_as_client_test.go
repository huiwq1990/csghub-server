package activity

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	mockdb "opencsg.com/csghub-server/_mocks/opencsg.com/csghub-server/builder/store/database"
	mockcomponent "opencsg.com/csghub-server/_mocks/opencsg.com/csghub-server/component"
	"opencsg.com/csghub-server/builder/multisync"
	"opencsg.com/csghub-server/builder/store/database"
	"opencsg.com/csghub-server/common/config"
)

func TestSyncAsClientDisabled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		saas    bool
		enabled bool
	}{
		{name: "disabled"},
		{name: "SaaS remains a no-op", saas: true, enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Saas: tc.saas}
			cfg.MultiSync.Enabled = tc.enabled
			// No dependencies: queued work must exit before reading settings or
			// contacting the remote source when disabled (or in SaaS mode).
			a := &Activities{config: cfg}
			require.NoError(t, a.SyncAsClient(context.Background()))
		})
	}
}

func TestSyncAsClientEnabled(t *testing.T) {
	failed := errors.New("sync failed")
	for _, tc := range []struct {
		name       string
		settingErr error
		syncErr    error
	}{
		{name: "success"},
		{name: "settings error", settingErr: failed},
		{name: "sync error", syncErr: failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.MultiSync.Enabled = true
			cfg.MultiSync.SaasAPIDomain = "https://sync.example.test"
			settings := mockdb.NewMockSyncClientSettingStore(t)
			syncer := mockcomponent.NewMockMultiSyncComponent(t)
			settings.EXPECT().First(mock.Anything).Return(&database.SyncClientSetting{Token: "test-token"}, tc.settingErr).Once()
			if tc.settingErr == nil {
				syncer.EXPECT().SyncAsClient(mock.Anything, mock.MatchedBy(func(source multisync.Client) bool {
					return source != nil
				})).Return(tc.syncErr).Once()
			}
			a := &Activities{config: cfg, multisync: syncer, stores: stores{syncClientSetting: settings}}
			err := a.SyncAsClient(context.Background())
			if tc.settingErr != nil || tc.syncErr != nil {
				require.ErrorIs(t, err, failed)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
