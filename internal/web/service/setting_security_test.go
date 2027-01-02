package service

import (
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/xlzd/gotp"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestResetSettingsRegeneratesSubscriptionPaths(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	for key, value := range map[string]string{
		"subPath":      "/sub/",
		"subJsonPath":  "/json/",
		"subClashPath": "/clash/",
		"webPort":      "8443",
	} {
		if err := s.saveSetting(key, value); err != nil {
			t.Fatalf("save %s: %v", key, err)
		}
	}

	if err := s.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}

	pathPattern := regexp.MustCompile(`^/[0-9a-z]{16}/$`)
	paths := map[string]string{}
	for _, key := range []string{"subPath", "subJsonPath", "subClashPath"} {
		value, err := s.getString(key)
		if err != nil {
			t.Fatalf("read %s: %v", key, err)
		}
		if !pathPattern.MatchString(value) {
			t.Errorf("%s = %q, want /<16 lowercase alphanumeric characters>/", key, value)
		}
		paths[key] = value
	}
	if paths["subPath"] == paths["subJsonPath"] || paths["subPath"] == paths["subClashPath"] || paths["subJsonPath"] == paths["subClashPath"] {
		t.Fatalf("subscription paths must be distinct: %v", paths)
	}
	if port, err := s.GetPort(); err != nil || port != 2053 {
		t.Fatalf("web port after reset = %d, %v; want 2053", port, err)
	}
}

// Without them its nodes refuse this panel, its masters take it for another one, and the reset schedules on
// its nodes follow a time zone nobody corrects any more.
func TestResetSettingsKeepsWhatNodesKnowThePanelBy(t *testing.T) {
	setupSettingTestDB(t)
	s, db := &SettingService{}, database.GetDB()
	if _, err := s.GetPanelGuid(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureMasterClientCert(); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"nodeMtlsClientCAPem": "a master's CA", "trafficResetZone": "Asia/Tehran", "webPort": "8443"} {
		if err := s.saveSetting(key, value); err != nil {
			t.Fatal(err)
		}
	}
	ranAt := time.UnixMilli(1_782_900_000_000)
	if err := SaveTrafficResets(ranAt, OwedTrafficResets{Inbounds: []int{3}}); err != nil {
		t.Fatal(err)
	}
	stored := func() map[string]string {
		var rows []model.Setting
		if err := db.Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		values := map[string]string{}
		for _, row := range rows {
			values[row.Key] = row.Value
		}
		return values
	}
	before := stored()
	if err := s.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	after := stored()
	for _, key := range []string{
		"nodeMtlsCaCertPem", "nodeMtlsCaKeyPem", "nodeMtlsClientCertPem", "nodeMtlsClientKeyPem", "nodeMtlsClientCertSha256",
		"nodeMtlsClientCAPem", "panelGuid", "trafficResetZone", "trafficResetsRunAt", "trafficResetsOwed", "configDataId",
	} {
		if before[key] == "" || after[key] != before[key] {
			t.Errorf("%s was not kept", key)
		}
	}
	if _, kept := after["webPort"]; kept {
		t.Error("the web port was not reset")
	}
}

func setupSettingTestDB(t *testing.T) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
}

func TestGetAllSettingViewRedactsSecrets(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	if err := s.saveSetting("tgBotToken", "telegram-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("twoFactorToken", "totp-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("ldapPassword", "ldap-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("smtpPassword", "smtp-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("discordBotToken", "discord-secret"); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ApiToken{Name: "test", Token: "api-secret", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}

	view, err := s.GetAllSettingView()
	if err != nil {
		t.Fatal(err)
	}
	if view.TgBotToken != "" || view.TwoFactorToken != "" || view.LdapPassword != "" || view.SmtpPassword != "" || view.DiscordBotToken != "" {
		t.Fatalf("settings view leaked secrets: %#v", view)
	}
	if !view.HasTgBotToken || !view.HasTwoFactorToken || !view.HasLdapPassword || !view.HasApiToken || !view.HasSmtpPassword || !view.HasDiscordBotToken {
		t.Fatalf("settings view did not report configured secret flags: %#v", view)
	}
}

func TestUpdateAllSettingPreservesRedactedSecrets(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	if err := s.saveSetting("tgBotToken", "telegram-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("ldapPassword", "ldap-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("twoFactorEnable", "true"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("twoFactorToken", "JBSWY3DPEHPK3PXP"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("smtpPassword", "smtp-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("discordBotToken", "discord-secret"); err != nil {
		t.Fatal(err)
	}

	view, err := s.GetAllSettingView()
	if err != nil {
		t.Fatal(err)
	}
	settings := &view.AllSetting
	if err := s.UpdateAllSetting(settings, SecretClears{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTgBotToken(); got != "telegram-secret" {
		t.Fatalf("tg token = %q, want preserved secret", got)
	}
	if got, _ := s.GetLdapPassword(); got != "ldap-secret" {
		t.Fatalf("ldap password = %q, want preserved secret", got)
	}
	if got, _ := s.GetTwoFactorToken(); got != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("2fa token = %q, want preserved secret", got)
	}
	if got, _ := s.GetSmtpPassword(); got != "smtp-secret" {
		t.Fatalf("smtp password = %q, want preserved secret", got)
	}
	if got, _ := s.GetDiscordBotToken(); got != "discord-secret" {
		t.Fatalf("discord token = %q, want preserved secret", got)
	}
}

func TestUpdateAllSettingClearsFlaggedSecrets(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	if err := s.saveSetting("tgBotToken", "telegram-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("ldapPassword", "ldap-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("smtpPassword", "smtp-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("discordBotToken", "discord-secret"); err != nil {
		t.Fatal(err)
	}

	view, err := s.GetAllSettingView()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAllSetting(&view.AllSetting, SecretClears{SmtpPassword: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSmtpPassword(); got != "" {
		t.Fatalf("smtp password = %q, want cleared", got)
	}
	if got, _ := s.GetTgBotToken(); got != "telegram-secret" {
		t.Fatalf("tg token = %q, unflagged secret must stay preserved", got)
	}
	if got, _ := s.GetLdapPassword(); got != "ldap-secret" {
		t.Fatalf("ldap password = %q, unflagged secret must stay preserved", got)
	}
	if got, _ := s.GetDiscordBotToken(); got != "discord-secret" {
		t.Fatalf("discord token = %q, unflagged secret must stay preserved", got)
	}

	view, err = s.GetAllSettingView()
	if err != nil {
		t.Fatal(err)
	}
	if view.HasSmtpPassword {
		t.Fatal("hasSmtpPassword must report false after clearing")
	}
	if err := s.UpdateAllSetting(&view.AllSetting, SecretClears{TgBotToken: true, LdapPassword: true, DiscordBotToken: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTgBotToken(); got != "" {
		t.Fatalf("tg token = %q, want cleared", got)
	}
	if got, _ := s.GetLdapPassword(); got != "" {
		t.Fatalf("ldap password = %q, want cleared", got)
	}
	if got, _ := s.GetDiscordBotToken(); got != "" {
		t.Fatalf("discord token = %q, want cleared", got)
	}

	view, err = s.GetAllSettingView()
	if err != nil {
		t.Fatal(err)
	}
	if view.HasDiscordBotToken {
		t.Fatal("hasDiscordBotToken must report false after clearing")
	}
}

func TestSanitizePublicHTTPURLBlocksPrivateAddressUnlessAllowed(t *testing.T) {
	if _, err := SanitizePublicHTTPURL("http://127.0.0.1:8080/hook", false); err == nil {
		t.Fatal("expected localhost URL to be blocked")
	}
	if got, err := SanitizePublicHTTPURL("http://127.0.0.1:8080/hook", true); err != nil || got != "http://127.0.0.1:8080/hook" {
		t.Fatalf("allowPrivate result = %q, %v", got, err)
	}
}

func TestVerifyTwoFactorCode(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	if err := s.saveSetting("twoFactorEnable", "true"); err != nil {
		t.Fatal(err)
	}
	const token = "JBSWY3DPEHPK3PXP"
	if err := s.saveSetting("twoFactorToken", token); err != nil {
		t.Fatal(err)
	}

	if err := s.VerifyTwoFactorCode(gotp.NewDefaultTOTP(token).Now()); err != nil {
		t.Fatalf("valid code rejected: %v", err)
	}
	if err := s.VerifyTwoFactorCode(gotp.NewDefaultTOTP(token).AtTime(time.Now().Add(-30 * time.Second))); err != nil {
		t.Fatalf("previous window code rejected: %v", err)
	}
	if err := s.VerifyTwoFactorCode("000000"); err == nil {
		t.Fatal("invalid code accepted")
	}
}

func TestGetSecret_FallbacksOnEmptyDatabaseSetting(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	if err := s.saveSetting("secret", ""); err != nil {
		t.Fatal(err)
	}

	secretBytes, err := s.GetSecret()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	secret := string(secretBytes)
	if len(secret) != 32 {
		t.Fatalf("secret length = %d, want 32-byte non-empty string", len(secret))
	}

	persisted, err := s.getString("secret")
	if err != nil {
		t.Fatalf("failed to retrieve persisted secret: %v", err)
	}
	if persisted != secret {
		t.Fatalf("persisted secret = %q, want %q", persisted, secret)
	}
}

// A secret saved in lower case made every later login panic in the TOTP decoder,
// and one saved empty or not base32 at all turned on a 2FA nobody can pass.
func TestUpdateAllSettingNormalizesAndValidatesTwoFactorToken(t *testing.T) {
	setupSettingTestDB(t)
	s := &SettingService{}
	// A PostgreSQL test database is shared: start from 2FA off and no secret.
	if err := s.saveSetting("twoFactorEnable", "false"); err != nil {
		t.Fatal(err)
	}
	if err := s.saveSetting("twoFactorToken", ""); err != nil {
		t.Fatal(err)
	}
	enable := func(token string) error {
		t.Helper()
		view, err := s.GetAllSettingView()
		if err != nil {
			t.Fatal(err)
		}
		settings := &view.AllSetting
		settings.TwoFactorEnable = true
		settings.TwoFactorToken = token
		return s.UpdateAllSetting(settings, SecretClears{})
	}

	for _, bad := range []string{"", "not base32!"} {
		if err := enable(bad); err == nil {
			t.Fatalf("2FA turned on with secret %q", bad)
		}
		if on, _ := s.GetTwoFactorEnable(); on {
			t.Fatalf("2FA stored as enabled after refusing secret %q", bad)
		}
	}

	if err := enable("jbsw y3dp ehpk 3pxp"); err != nil {
		t.Fatalf("enable with a lower-case grouped secret: %v", err)
	}
	if got, _ := s.GetTwoFactorToken(); got != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("stored 2FA secret = %q, want the normalized base32 key", got)
	}
	if err := s.VerifyTwoFactorCode(gotp.NewDefaultTOTP("JBSWY3DPEHPK3PXP").Now()); err != nil {
		t.Fatalf("valid code rejected after save: %v", err)
	}
}
