package service

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	homepageDownloadsCacheTTL = time.Hour
	// A failed lookup with nothing cached is retried sooner so one outage or
	// rate-limited window does not hide the packages for a full hour.
	homepageDownloadsRetryTTL = 5 * time.Minute
)

var ErrHomepageDownloadNotFound = errors.New("homepage download not found")

type HomepageDownload struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

type HomepageDownloads struct {
	CCSwitch    []HomepageDownload `json:"cc_switch,omitempty"`
	Antigravity []HomepageDownload `json:"antigravity,omitempty"`
}

type homepageDownloadsCache struct {
	sync.Mutex
	downloads HomepageDownloads
	expiresAt time.Time
}

var latestHomepageDownloads homepageDownloadsCache

// The download page also lists Antigravity IDE under edgedl.me.gvt1.com; the
// homepage offers the Antigravity desktop app, which lives in the
// antigravity-hub bucket.
var antigravityDownloadPattern = regexp.MustCompile(`https://storage\.googleapis\.com/antigravity-public/antigravity-hub/[0-9][^/"'\\\s<>]*/(windows-x64|windows-arm|darwin-arm|darwin-x64|linux-x64|linux-arm)/Antigravity(?:-x64|-arm64)?\.(?:exe|dmg|tar\.gz)`)

// GetHomepageDownloads returns the publisher URLs. The frontend picks the
// proxy or direct link from the current download mode, so a cached response
// never carries links for a mode the administrator has since switched away from.
func GetHomepageDownloads(ctx context.Context) HomepageDownloads {
	return getLatestHomepageDownloads(ctx)
}

func getLatestHomepageDownloads(ctx context.Context) HomepageDownloads {
	latestHomepageDownloads.Lock()
	defer latestHomepageDownloads.Unlock()

	now := time.Now()
	if !now.Before(latestHomepageDownloads.expiresAt) {
		client := &http.Client{Timeout: 8 * time.Second}
		updated := HomepageDownloads{}
		if packages, err := fetchCCSwitchDownloads(ctx, client); err == nil {
			updated.CCSwitch = packages
		} else {
			updated.CCSwitch = latestHomepageDownloads.downloads.CCSwitch
		}
		if packages, err := fetchAntigravityDownloads(ctx, client); err == nil {
			updated.Antigravity = packages
		} else {
			updated.Antigravity = latestHomepageDownloads.downloads.Antigravity
		}
		latestHomepageDownloads.downloads = updated
		latestHomepageDownloads.expiresAt = now.Add(homepageDownloadsCacheTTL)
		if len(updated.CCSwitch) == 0 || len(updated.Antigravity) == 0 {
			latestHomepageDownloads.expiresAt = now.Add(homepageDownloadsRetryTTL)
		}
	}

	return HomepageDownloads{
		CCSwitch:    append([]HomepageDownload(nil), latestHomepageDownloads.downloads.CCSwitch...),
		Antigravity: append([]HomepageDownload(nil), latestHomepageDownloads.downloads.Antigravity...),
	}
}

// HomepageDownloadsEnabled reports whether the homepage uses the simple style,
// the only style whose pages list and proxy client downloads. Other styles keep
// the download endpoints closed so nobody can spend server traffic through them.
func HomepageDownloadsEnabled() bool {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap["HomePageStyleConfig"]
	common.OptionMapRWMutex.RUnlock()
	var config struct {
		Style string `json:"style"`
	}
	if err := common.UnmarshalJsonStr(raw, &config); err != nil {
		return false
	}
	return config.Style == "simple"
}

func HomepageDownloadResponse(ctx context.Context, provider, id, rangeHeader string) (*http.Response, string, error) {
	sourceURL, err := homepageDownloadSourceURL(ctx, provider, id)
	if err != nil {
		return nil, "", err
	}
	parsedURL, err := url.Parse(sourceURL)
	if err != nil || parsedURL.Scheme != "https" || !allowedHomepageDownloadHost(provider, parsedURL.Hostname()) {
		return nil, "", fmt.Errorf("unsupported homepage download source")
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("User-Agent", "new-api-homepage-downloads")
	if strings.HasPrefix(rangeHeader, "bytes=") {
		request.Header.Set("Range", rangeHeader)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 10 || request.URL.Scheme != "https" || !allowedHomepageDownloadHost(provider, request.URL.Hostname()) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, "", err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		response.Body.Close()
		return nil, "", fmt.Errorf("homepage download source returned %d", response.StatusCode)
	}

	// Storage hosts such as GitHub release assets serve files under opaque
	// object names, so the publisher's Content-Disposition name wins.
	filename := ""
	if _, params, parseErr := mime.ParseMediaType(response.Header.Get("Content-Disposition")); parseErr == nil {
		filename = path.Base(strings.ReplaceAll(params["filename"], "\\", "/"))
	}
	if filename == "" || filename == "." || filename == "/" {
		filename = path.Base(response.Request.URL.Path)
		if decoded, decodeErr := url.PathUnescape(filename); decodeErr == nil {
			filename = decoded
		}
	}
	if filename == "" || filename == "." || filename == "/" {
		filename = provider + "-" + id
	}
	return response, mime.FormatMediaType("attachment", map[string]string{"filename": filename}), nil
}

func homepageDownloadSourceURL(ctx context.Context, provider, id string) (string, error) {
	switch provider {
	case "claude":
		platform, ok := map[string]string{
			"windows-x64":   "win32/x64",
			"windows-arm64": "win32/arm64",
			"macos":         "darwin/universal",
		}[id]
		if !ok {
			break
		}
		// claude.ai sits behind a bot check that rejects many server IPs, so
		// the installer is located through the release feed on downloads.claude.ai.
		if target, err := claudeInstallerURL(ctx, platform); err == nil {
			return target, nil
		}
		if platform == "darwin/universal" {
			return "https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect", nil
		}
		return "https://claude.ai/api/desktop/" + platform + "/offline/latest/redirect", nil
	case "codex":
		if target, ok := map[string]string{
			"macos-arm64": "https://persistent.oaistatic.com/codex-app-prod/Codex.dmg",
			"windows-x64": "https://get.microsoft.com/installer/download/9PLM9XGG6VKS",
		}[id]; ok {
			return target, nil
		}
	case "cc_switch", "antigravity":
		downloads := getLatestHomepageDownloads(ctx)
		packages := downloads.CCSwitch
		if provider == "antigravity" {
			packages = downloads.Antigravity
		}
		for _, download := range packages {
			if download.ID == id {
				return download.URL, nil
			}
		}
	}
	return "", ErrHomepageDownloadNotFound
}

func allowedHomepageDownloadHost(provider, hostname string) bool {
	hostname = strings.ToLower(strings.TrimSuffix(hostname, "."))
	allowedHosts := map[string][]string{
		"cc_switch":   {"github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com"},
		"claude":      {"claude.ai", "claude.com", "downloads.claude.ai", "anthropic.com", "anthropic-downloads.s3.amazonaws.com", "claude-desktop-updates.s3.amazonaws.com"},
		"codex":       {"persistent.oaistatic.com", "openai.com", "oaistatic.com", "get.microsoft.com"},
		"antigravity": {"storage.googleapis.com"},
	}
	for _, allowedHost := range allowedHosts[provider] {
		if hostname == allowedHost {
			return true
		}
	}
	return false
}

var claudeReleaseBuildPattern = regexp.MustCompile(`^https://downloads\.claude\.ai/releases/darwin/universal/([0-9][0-9.]*)/Claude-([0-9a-f]{40})\.zip$`)

// claudeInstallerURL builds the installer URL for a platform from the macOS
// release feed; every platform shares the version and build hash it lists.
func claudeInstallerURL(ctx context.Context, platform string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://downloads.claude.ai/releases/darwin/universal/RELEASES.json", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "new-api-homepage-downloads")
	response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Claude release feed returned %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var feed struct {
		CurrentRelease string `json:"currentRelease"`
		Releases       []struct {
			Version  string `json:"version"`
			UpdateTo struct {
				URL string `json:"url"`
			} `json:"updateTo"`
		} `json:"releases"`
	}
	if err := common.Unmarshal(body, &feed); err != nil {
		return "", err
	}
	for _, release := range feed.Releases {
		if release.Version != feed.CurrentRelease {
			continue
		}
		match := claudeReleaseBuildPattern.FindStringSubmatch(release.UpdateTo.URL)
		if match == nil || match[1] != release.Version {
			break
		}
		if platform == "darwin/universal" {
			return "https://downloads.claude.ai/releases/" + platform + "/" + match[1] + "/Claude-" + match[2] + ".dmg", nil
		}
		// The Windows ClaudeSetup exe is an online stub, and the standard MSIX
		// still downloads the Cowork VM and Claude Code on first use. The
		// offline MSIX bundles both, so it installs and runs without reaching
		// Anthropic's download hosts.
		return "https://downloads.claude.ai/releases-offline/" + platform + "/" + match[1] + "/Claude-" + match[2] + "-offline.msix", nil
	}
	return "", fmt.Errorf("Claude release feed has no usable current release")
}

func fetchCCSwitchDownloads(ctx context.Context, client *http.Client) ([]HomepageDownload, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/farion1231/cc-switch/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "new-api-homepage-downloads")

	response, err := client.Do(request)
	if err == nil {
		defer response.Body.Close()
		if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
			body, readErr := io.ReadAll(response.Body)
			if readErr != nil {
				return nil, readErr
			}
			return parseCCSwitchRelease(body)
		}
	}

	// The anonymous GitHub API allows 60 requests an hour per IP, which a
	// shared egress IP exhausts quickly. The releases/latest page redirect is
	// not counted against that limit and names the latest stable tag, and the
	// installer names follow a fixed pattern under that tag.
	tagRequest, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/farion1231/cc-switch/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	tagRequest.Header.Set("User-Agent", "new-api-homepage-downloads")
	tagClient := *client
	tagClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tagResponse, err := tagClient.Do(tagRequest)
	if err != nil {
		return nil, err
	}
	tagResponse.Body.Close()
	return ccSwitchDownloadsForReleasePage(tagResponse.Header.Get("Location"))
}

var ccSwitchReleaseTagPattern = regexp.MustCompile(`^https://github\.com/farion1231/cc-switch/releases/tag/(v[0-9]+(?:\.[0-9]+)*)$`)

var ccSwitchPackages = []struct{ suffix, id, label string }{
	{"-Windows.msi", "windows-x64", "Windows x64"},
	{"-Windows-arm64.msi", "windows-arm64", "Windows ARM64"},
	{"-macOS.dmg", "macos", "macOS"},
	{"-Linux-x86_64.AppImage", "linux-x64", "Linux x64 (.AppImage)"},
	{"-Linux-arm64.AppImage", "linux-arm64", "Linux ARM64 (.AppImage)"},
}

func ccSwitchDownloadsForReleasePage(location string) ([]HomepageDownload, error) {
	match := ccSwitchReleaseTagPattern.FindStringSubmatch(location)
	if match == nil {
		return nil, fmt.Errorf("CC Switch latest release redirect is not a stable tag")
	}
	tag := match[1]
	packages := make([]HomepageDownload, 0, len(ccSwitchPackages))
	for _, platform := range ccSwitchPackages {
		packages = append(packages, HomepageDownload{
			ID:    platform.id,
			Label: platform.label,
			URL:   "https://github.com/farion1231/cc-switch/releases/download/" + tag + "/CC-Switch-" + tag + platform.suffix,
		})
	}
	return packages, nil
}

func parseCCSwitchRelease(body []byte) ([]HomepageDownload, error) {
	var release struct {
		Draft      bool `json:"draft"`
		Prerelease bool `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := common.Unmarshal(body, &release); err != nil {
		return nil, err
	}
	if release.Draft || release.Prerelease {
		return nil, fmt.Errorf("CC Switch latest release is not stable")
	}

	packages := make([]HomepageDownload, 0, len(ccSwitchPackages))
	for _, asset := range release.Assets {
		for _, platform := range ccSwitchPackages {
			if !strings.HasSuffix(asset.Name, platform.suffix) || !strings.HasPrefix(asset.URL, "https://github.com/farion1231/cc-switch/releases/download/") {
				continue
			}
			packages = append(packages, HomepageDownload{ID: platform.id, Label: platform.label, URL: asset.URL})
			break
		}
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("CC Switch release has no supported installer assets")
	}
	return packages, nil
}

func fetchAntigravityDownloads(ctx context.Context, client *http.Client) ([]HomepageDownload, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://antigravity.google/download/", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; new-api-homepage-downloads)")

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Antigravity download page returned %d", response.StatusCode)
	}

	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return parseAntigravityDownloads(bodyBytes)
}

func parseAntigravityDownloads(body []byte) ([]HomepageDownload, error) {
	matches := antigravityDownloadPattern.FindAllStringSubmatch(html.UnescapeString(string(body)), -1)
	labels := map[string]string{
		"windows-x64": "Windows x64",
		"windows-arm": "Windows ARM64",
		"darwin-arm":  "macOS Apple Silicon",
		"darwin-x64":  "macOS Intel",
		"linux-x64":   "Linux x64 (.tar.gz)",
		"linux-arm":   "Linux ARM64 (.tar.gz)",
	}
	packages := make([]HomepageDownload, 0, len(labels))
	seen := make(map[string]struct{}, len(labels))
	for _, match := range matches {
		label, ok := labels[match[1]]
		if !ok {
			continue
		}
		if _, ok := seen[match[1]]; ok {
			continue
		}
		seen[match[1]] = struct{}{}
		packages = append(packages, HomepageDownload{ID: match[1], Label: label, URL: match[0]})
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("Antigravity page has no supported installer links")
	}
	return packages, nil
}
