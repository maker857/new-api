package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestParseCCSwitchReleaseUsesOnlyOfficialLatestReleaseAssets(t *testing.T) {
	body := []byte(`{"draft":false,"prerelease":false,"assets":[{"name":"CC-Switch-v9.1.0-Windows.msi","browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v9.1.0/CC-Switch-v9.1.0-Windows.msi"},{"name":"CC-Switch-v9.1.0-Windows-arm64.msi","browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v9.1.0/CC-Switch-v9.1.0-Windows-arm64.msi"},{"name":"CC-Switch-v9.1.0-macOS.dmg","browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v9.1.0/CC-Switch-v9.1.0-macOS.dmg"},{"name":"CC-Switch-v9.1.0-Linux-x86_64.AppImage","browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v9.1.0/CC-Switch-v9.1.0-Linux-x86_64.AppImage"},{"name":"CC-Switch-v9.1.0-Linux-arm64.AppImage","browser_download_url":"https://github.com/farion1231/cc-switch/releases/download/v9.1.0/CC-Switch-v9.1.0-Linux-arm64.AppImage"},{"name":"CC-Switch-v9.1.0-Windows.msi","browser_download_url":"https://example.com/installer.msi"}]}`)

	packages, err := parseCCSwitchRelease(body)
	require.NoError(t, err)
	require.Len(t, packages, 5)
	require.Equal(t, "windows-x64", packages[0].ID)
	require.Equal(t, "Windows x64", packages[0].Label)
	require.Contains(t, packages[0].URL, "/v9.1.0/")
}

func TestParseCCSwitchReleaseRejectsDraftAndMissingAssets(t *testing.T) {
	_, err := parseCCSwitchRelease([]byte(`{"draft":true,"assets":[]}`))
	require.Error(t, err)
	_, err = parseCCSwitchRelease([]byte(`{"draft":false,"prerelease":false,"assets":[]}`))
	require.Error(t, err)
}

func TestCCSwitchDownloadsForReleasePageBuildsInstallerURLsFromStableTag(t *testing.T) {
	packages, err := ccSwitchDownloadsForReleasePage("https://github.com/farion1231/cc-switch/releases/tag/v4.0.56")
	require.NoError(t, err)
	require.Len(t, packages, 5)
	require.Equal(t, HomepageDownload{
		ID:    "windows-x64",
		Label: "Windows x64",
		URL:   "https://github.com/farion1231/cc-switch/releases/download/v4.0.56/CC-Switch-v4.0.56-Windows.msi",
	}, packages[0])

	for _, location := range []string{
		"",
		"https://github.com/farion1231/cc-switch/releases",
		"https://github.com/farion1231/cc-switch/releases/tag/v4.1.0-beta",
		"https://github.com/evil/cc-switch/releases/tag/v4.0.56",
	} {
		_, err := ccSwitchDownloadsForReleasePage(location)
		require.Error(t, err, location)
	}
}

func TestParseAntigravityDownloadsFindsCurrentOfficialPackages(t *testing.T) {
	hub := "https://storage.googleapis.com/antigravity-public/antigravity-hub/2.41.2-1/"
	body := []byte(`<a href="https://edgedl.me.gvt1.com/edgedl/release2/a/stable/2.10.0/windows-x64/Antigravity%20IDE.exe">IDE</a> ` +
		hub + `windows-x64/Antigravity-x64.exe ` + hub + `windows-arm/Antigravity-arm64.exe ` +
		hub + `darwin-arm/Antigravity.dmg ` + hub + `darwin-x64/Antigravity.dmg ` +
		hub + `linux-x64/Antigravity.tar.gz ` + hub + `linux-arm/Antigravity.tar.gz`)

	packages, err := parseAntigravityDownloads(body)
	require.NoError(t, err)
	require.Equal(t, []HomepageDownload{
		{ID: "windows-x64", Label: "Windows x64", URL: hub + "windows-x64/Antigravity-x64.exe"},
		{ID: "windows-arm", Label: "Windows ARM64", URL: hub + "windows-arm/Antigravity-arm64.exe"},
		{ID: "darwin-arm", Label: "macOS Apple Silicon", URL: hub + "darwin-arm/Antigravity.dmg"},
		{ID: "darwin-x64", Label: "macOS Intel", URL: hub + "darwin-x64/Antigravity.dmg"},
		{ID: "linux-x64", Label: "Linux x64 (.tar.gz)", URL: hub + "linux-x64/Antigravity.tar.gz"},
		{ID: "linux-arm", Label: "Linux ARM64 (.tar.gz)", URL: hub + "linux-arm/Antigravity.tar.gz"},
	}, packages)
}

func TestParseAntigravityDownloadsRejectsUnknownOrMissingLinks(t *testing.T) {
	_, err := parseAntigravityDownloads([]byte(`https://example.com/stable/3.4/windows-x64/Antigravity%20IDE.exe`))
	require.Error(t, err)
}

func TestHomepageDownloadSourceURLUsesAllowlistedPlatformMappings(t *testing.T) {
	tests := []struct {
		provider string
		id       string
		want     string
	}{
		{"codex", "macos-arm64", "https://persistent.oaistatic.com/codex-app-prod/Codex.dmg"},
		{"codex", "windows-x64", "https://get.microsoft.com/installer/download/9PLM9XGG6VKS"},
	}

	for _, test := range tests {
		got, err := homepageDownloadSourceURL(t.Context(), test.provider, test.id)
		require.NoError(t, err)
		require.Equal(t, test.want, got)
	}

	_, err := homepageDownloadSourceURL(t.Context(), "claude", "https://example.com/file")
	require.ErrorIs(t, err, ErrHomepageDownloadNotFound)
	_, err = homepageDownloadSourceURL(t.Context(), "unknown", "any")
	require.ErrorIs(t, err, ErrHomepageDownloadNotFound)
}

func TestHomepageDownloadHostAllowlistRequiresExactHTTPSHosts(t *testing.T) {
	require.True(t, allowedHomepageDownloadHost("cc_switch", "release-assets.githubusercontent.com"))
	require.False(t, allowedHomepageDownloadHost("cc_switch", "evil.github.com"))
	require.False(t, allowedHomepageDownloadHost("cc_switch", "example.com"))
}

func TestHomepageDownloadsEnabledOnlyForSimpleHomepageStyle(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, hadPrevious := common.OptionMap["HomePageStyleConfig"]
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		if hadPrevious {
			common.OptionMap["HomePageStyleConfig"] = previous
			return
		}
		delete(common.OptionMap, "HomePageStyleConfig")
	})

	tests := map[string]bool{
		"":                    false,
		"not json":            false,
		`{"style":"default"}`: false,
		`{"style":"Simple"}`:  false,
		`{"style":"simple"}`:  true,
		`{"style":"simple","downloadMode":"direct"}`: true,
	}
	for config, expected := range tests {
		common.OptionMapRWMutex.Lock()
		common.OptionMap["HomePageStyleConfig"] = config
		common.OptionMapRWMutex.Unlock()
		require.Equal(t, expected, HomepageDownloadsEnabled(), config)
	}
}
