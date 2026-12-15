package service

import (
	"testing"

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

func TestParseAntigravityDownloadsFindsCurrentOfficialPackages(t *testing.T) {
	body := []byte(`https://edgedl.me.gvt1.com/edgedl/release2/a/stable/3.4.5/windows-x64/Antigravity%20IDE.exe https://edgedl.me.gvt1.com/edgedl/release2/a/stable/3.4.5/windows-arm64/Antigravity%20IDE.exe https://edgedl.me.gvt1.com/edgedl/release2/a/stable/3.4.5/darwin-arm/Antigravity%20IDE.dmg https://edgedl.me.gvt1.com/edgedl/release2/a/stable/3.4.5/darwin-x64/Antigravity%20IDE.dmg`)

	packages, err := parseAntigravityDownloads(body)
	require.NoError(t, err)
	require.Len(t, packages, 4)
	require.Equal(t, "windows-x64", packages[0].ID)
	require.Contains(t, packages[0].URL, "/stable/3.4.5/")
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
		{"claude", "windows-x64", "https://claude.ai/api/desktop/win32/x64/setup/latest/redirect"},
		{"claude", "windows-arm64", "https://claude.ai/api/desktop/win32/arm64/setup/latest/redirect"},
		{"claude", "macos", "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect"},
		{"codex", "macos-arm64", "https://persistent.oaistatic.com/codex-app-prod/Codex.dmg"},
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

func TestHomepageDownloadsProxyURLsPreservePlatformIDs(t *testing.T) {
	downloads := HomepageDownloads{Antigravity: []HomepageDownload{{ID: "windows-x64", Label: "Windows x64", URL: "https://edgedl.me.gvt1.com/file.exe"}}}
	proxied := homepageDownloadsWithProxyURLs(downloads)
	require.Equal(t, "/api/home/downloads/file?provider=antigravity&id=windows-x64", proxied.Antigravity[0].URL)
	require.Equal(t, "windows-x64", proxied.Antigravity[0].ID)
	require.Equal(t, "https://edgedl.me.gvt1.com/file.exe", downloads.Antigravity[0].URL)
}

func TestHomepageDownloadHostAllowlistRequiresExactHTTPSHosts(t *testing.T) {
	require.True(t, allowedHomepageDownloadHost("cc_switch", "release-assets.githubusercontent.com"))
	require.False(t, allowedHomepageDownloadHost("cc_switch", "evil.github.com"))
	require.False(t, allowedHomepageDownloadHost("cc_switch", "example.com"))
}
