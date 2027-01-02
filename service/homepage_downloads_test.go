package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePonyofishReleaseUsesOnlyOfficialLatestReleaseAssets(t *testing.T) {
	body := []byte(`{"tag_name":"v0.7.7","draft":false,"prerelease":false,"assets":[{"name":"PonyoFish-Setup-0.7.7.exe","browser_download_url":"https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/PonyoFish-Setup-0.7.7.exe"},{"name":"manifest.json","browser_download_url":"https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/manifest.json"},{"name":"PonyoFish-Setup-0.7.7.exe","browser_download_url":"https://example.com/evil.exe"}]}`)

	rel, err := parsePonyofishRelease(body)
	require.NoError(t, err)
	assert.Equal(t, "0.7.7", rel.Version)
	assert.Equal(t, "v0.7.7", rel.Tag)
	assert.Equal(t, "PonyoFish-Setup-0.7.7.exe", rel.ExeFilename)
	assert.Equal(t, "https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/PonyoFish-Setup-0.7.7.exe", rel.ExeURL)
	assert.Equal(t, "https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/manifest.json", rel.ManifestURL)
}

func TestParsePonyofishReleaseRejectsDraftAndMissingAssets(t *testing.T) {
	_, err := parsePonyofishRelease([]byte(`{"draft":true,"assets":[]}`))
	require.Error(t, err)
	_, err = parsePonyofishRelease([]byte(`{"draft":false,"prerelease":false,"assets":[{"name":"manifest.json","browser_download_url":"https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/manifest.json"}]}`))
	require.Error(t, err)
}

func TestPonyofishReleaseForPageBuildsURLsFromStableTag(t *testing.T) {
	rel, err := ponyofishReleaseForPage("https://github.com/kalisam2015/ponyofish/releases/tag/v0.7.7")
	require.NoError(t, err)
	assert.Equal(t, "0.7.7", rel.Version)
	assert.Equal(t, "https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/PonyoFish-Setup-0.7.7.exe", rel.ExeURL)
	assert.Equal(t, "https://github.com/kalisam2015/ponyofish/releases/download/v0.7.7/manifest.json", rel.ManifestURL)

	for _, location := range []string{
		"",
		"https://github.com/kalisam2015/ponyofish/releases",
		"https://github.com/kalisam2015/ponyofish/releases/tag/v0.7.6-beta",
		"https://github.com/evil/ponyofish/releases/tag/v0.7.6",
	} {
		_, err := ponyofishReleaseForPage(location)
		require.Error(t, err, location)
	}
}

func TestSyncPonyofishBundleVerifiesIntegrityAndPreservesRawManifestBytes(t *testing.T) {
	exeV1 := []byte("brandhelper-exe-v1-binary-payload")
	sumV1 := sha256.Sum256(exeV1)
	payloadV1 := fmt.Sprintf(`{"helper":{"version":"0.7.6","size":%d,"sha256":"%s","urls":[]}}`, len(exeV1), hex.EncodeToString(sumV1[:]))
	// Deliberate custom whitespace to verify raw bytes are preserved verbatim.
	rawManifestV1 := []byte("{\n  \"payload\":  \"" + base64.StdEncoding.EncodeToString([]byte(payloadV1)) + "\",\n  \"sig\": \"test-sig-v1\"\n}\n")

	var serveCorruptExe atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0.7.6/manifest.json":
			_, _ = w.Write(rawManifestV1)
		case "/v0.7.6/BrandHelper-Setup-0.7.6.exe":
			if serveCorruptExe.Load() {
				_, _ = w.Write([]byte("corrupted-bytes"))
				return
			}
			_, _ = w.Write(exeV1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cacheDir, _ := setupHomepageDownloadCacheTest(t, server, nil)
	latestHomepageDownloads.Lock()
	prevRel := latestHomepageDownloads.ponyofish
	prevExp := latestHomepageDownloads.ponyofishExpiresAt
	latestHomepageDownloads.ponyofish = &ponyofishRelease{
		Version:     "0.7.6",
		Tag:         "v0.7.6",
		ExeURL:      server.URL + "/v0.7.6/BrandHelper-Setup-0.7.6.exe",
		ExeFilename: "BrandHelper-Setup-0.7.6.exe",
		ManifestURL: server.URL + "/v0.7.6/manifest.json",
	}
	latestHomepageDownloads.ponyofishExpiresAt = homepageDownloadNow().Add(time.Hour)
	latestHomepageDownloads.Unlock()
	t.Cleanup(func() {
		latestHomepageDownloads.Lock()
		latestHomepageDownloads.ponyofish = prevRel
		latestHomepageDownloads.ponyofishExpiresAt = prevExp
		latestHomepageDownloads.Unlock()
	})

	// Corrupted exe must fail verification and leave nothing cached.
	serveCorruptExe.Store(true)
	err := syncPonyofishBundle(t.Context(), cacheDir, false)
	require.Error(t, err)
	_, _, hasExe := loadValidHomepageDownloadCache(cacheDir, "ponyofish", "windows-x64")
	assert.False(t, hasExe)

	// Valid exe succeeds and preserves exact raw manifest.json bytes.
	serveCorruptExe.Store(false)
	require.NoError(t, syncPonyofishBundle(t.Context(), cacheDir, false))

	manifestPkg, err := OpenCachedHelperFile(t.Context(), "manifest.json")
	require.NoError(t, err)
	defer manifestPkg.Close()
	gotManifest, err := io.ReadAll(manifestPkg.File)
	require.NoError(t, err)
	assert.Equal(t, rawManifestV1, gotManifest)
	assert.Empty(t, manifestPkg.ContentDisposition)

	exePkg, err := OpenCachedHelperFile(t.Context(), "BrandHelper-Setup-0.7.6.exe")
	require.NoError(t, err)
	defer exePkg.Close()
	gotExe, err := io.ReadAll(exePkg.File)
	require.NoError(t, err)
	assert.Equal(t, exeV1, gotExe)
	assert.Equal(t, "BrandHelper-Setup-0.7.6.exe", exePkg.Filename)

	// Requesting an unknown version or unsafe path returns not found.
	_, err = OpenCachedHelperFile(t.Context(), "BrandHelper-Setup-0.7.5.exe")
	require.ErrorIs(t, err, ErrHomepageDownloadNotFound)
	_, err = OpenCachedHelperFile(t.Context(), "../secret.txt")
	require.ErrorIs(t, err, ErrHomepageDownloadNotFound)
}

func TestHomepageDownloadSyncSettingsAndDefaultStyleGate(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, hadPrevious := common.OptionMap["HomePageStyleConfig"]
	common.OptionMap["HomePageStyleConfig"] = `{"style":"default","downloadMode":"proxy","downloadSyncMinutes":{"ponyofish":2,"claude":0,"codex":60}}`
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

	enabled, mode, syncMins := homepageDownloadsSettings()
	assert.False(t, enabled)
	assert.Equal(t, "proxy", mode)
	assert.Equal(t, 5, syncMins["ponyofish"])
	assert.Equal(t, 0, syncMins["claude"])
	assert.Equal(t, 60, syncMins["codex"])
	assert.Equal(t, defaultClientSyncMinutes, syncMins["antigravity"])

	// Default style must refuse manual sync trigger.
	require.ErrorIs(t, TriggerHomepageDownloadSync("ponyofish"), ErrHomepageDownloadsClosed)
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
	require.True(t, allowedHomepageDownloadHost("ponyofish", "release-assets.githubusercontent.com"))
	require.False(t, allowedHomepageDownloadHost("ponyofish", "evil.github.com"))
	require.False(t, allowedHomepageDownloadHost("ponyofish", "example.com"))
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

func setupHomepageDownloadCacheTest(t *testing.T, server *httptest.Server, resolver func(context.Context, string, string) (string, bool, error)) (cacheDir string, advance func(time.Duration)) {
	t.Helper()
	cacheDir = t.TempDir()
	t.Setenv("HOMEPAGE_DOWNLOAD_CACHE_DIR", cacheDir)

	var mu sync.Mutex
	current := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	prevNow := homepageDownloadNow
	prevTransport := homepageDownloadTransport
	prevResolver := homepageDownloadResolver
	prevHostCheck := homepageDownloadHostCheck

	homepageDownloadNow = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return current
	}
	homepageDownloadTransport = server.Client().Transport
	homepageDownloadResolver = resolver
	homepageDownloadHostCheck = func(provider, hostname string) bool {
		return hostname == "127.0.0.1" || hostname == "localhost"
	}

	t.Cleanup(func() {
		homepageDownloadNow = prevNow
		homepageDownloadTransport = prevTransport
		homepageDownloadResolver = prevResolver
		homepageDownloadHostCheck = prevHostCheck
	})

	return cacheDir, func(d time.Duration) {
		mu.Lock()
		current = current.Add(d)
		mu.Unlock()
	}
}

func readCachedHomepagePackage(t *testing.T, provider, id string) (string, *HomepageDownloadFile) {
	t.Helper()
	pkg, err := OpenCachedHomepageDownload(t.Context(), provider, id)
	require.NoError(t, err)
	defer pkg.Close()
	var reader io.Reader
	if pkg.File != nil {
		reader = pkg.File
	} else {
		reader = pkg.Stream
	}
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	return string(data), pkg
}

func waitForHomepageDownloadIdle(t *testing.T, provider, id string) {
	t.Helper()
	key := provider + ":" + id
	for {
		homepageDownloadFlightMu.Lock()
		flight := homepageDownloadFlights[key]
		homepageDownloadFlightMu.Unlock()
		if flight == nil {
			return
		}
		select {
		case <-flight.done:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for background refresh of %s", key)
		}
	}
}

func TestOpenCachedHomepageDownloadVersionedURLCachesAndReplacesOnUpdate(t *testing.T) {
	var getCalls atomic.Int32
	var activePath atomic.Value
	v2Started := make(chan struct{}, 1)
	releaseV2 := make(chan struct{})

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		getCalls.Add(1)
		switch r.URL.Path {
		case "/v1.0.0/CC-Switch-v1.0.0-Windows.msi":
			w.Header().Set("Content-Disposition", `attachment; filename="CC-Switch-v1.0.0-Windows.msi"`)
			_, _ = w.Write([]byte("installer-v1"))
		case "/v2.0.0/CC-Switch-v2.0.0-Windows.msi":
			select {
			case v2Started <- struct{}{}:
			default:
			}
			<-releaseV2
			w.Header().Set("Content-Disposition", `attachment; filename="CC-Switch-v2.0.0-Windows.msi"`)
			_, _ = w.Write([]byte("installer-v2-updated"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	activePath.Store("/v1.0.0/CC-Switch-v1.0.0-Windows.msi")
	cacheDir, advance := setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		return server.URL + activePath.Load().(string), true, nil
	})

	// First download pulls from upstream and populates disk cache.
	body, pkg := readCachedHomepagePackage(t, "cc_switch", "windows-x64")
	assert.Equal(t, "installer-v1", body)
	assert.Equal(t, "CC-Switch-v1.0.0-Windows.msi", pkg.Filename)
	assert.Equal(t, int32(1), getCalls.Load())

	// Repeated downloads hit disk cache without contacting upstream.
	body, _ = readCachedHomepagePackage(t, "cc_switch", "windows-x64")
	assert.Equal(t, "installer-v1", body)
	assert.Equal(t, int32(1), getCalls.Load())

	// Upstream releases v2.0.0: while v2 is still downloading in the background,
	// callers immediately receive the existing v1 cache without blocking.
	advance(time.Second)
	activePath.Store("/v2.0.0/CC-Switch-v2.0.0-Windows.msi")
	body, pkg = readCachedHomepagePackage(t, "cc_switch", "windows-x64")
	assert.Equal(t, "installer-v1", body)
	assert.Equal(t, "CC-Switch-v1.0.0-Windows.msi", pkg.Filename)
	<-v2Started

	// Another caller during the in-flight v2 download also gets v1 and does not start a duplicate fetch.
	body, _ = readCachedHomepagePackage(t, "cc_switch", "windows-x64")
	assert.Equal(t, "installer-v1", body)

	// Once v2 finishes downloading, subsequent downloads serve v2 and the old file is removed.
	close(releaseV2)
	waitForHomepageDownloadIdle(t, "cc_switch", "windows-x64")

	body, pkg = readCachedHomepagePackage(t, "cc_switch", "windows-x64")
	assert.Equal(t, "installer-v2-updated", body)
	assert.Equal(t, "CC-Switch-v2.0.0-Windows.msi", pkg.Filename)
	assert.Equal(t, int32(2), getCalls.Load())

	matches, err := filepath.Glob(filepath.Join(cacheDir, "cc_switch__windows-x64__*.pkg"))
	require.NoError(t, err)
	assert.Len(t, matches, 1, "old cached installer file should be cleaned up")
}

func TestOpenCachedHomepageDownloadFixedURLValidatesUpstreamBeforeRedownloading(t *testing.T) {
	var headCalls atomic.Int32
	var getCalls atomic.Int32
	var mu sync.Mutex
	etag := `"v1"`
	payload := "codex-v1"
	failUpstream := false
	rejectHead := false

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curETag := etag
		curPayload := payload
		curFail := failUpstream
		curRejectHead := rejectHead
		mu.Unlock()

		if curFail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.Method == http.MethodHead {
			headCalls.Add(1)
			if curRejectHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.Header.Get("If-None-Match") == curETag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", curETag)
			w.WriteHeader(http.StatusOK)
			return
		}

		getCalls.Add(1)
		if r.Header.Get("If-None-Match") == curETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", curETag)
		_, _ = w.Write([]byte(curPayload))
	}))
	defer server.Close()

	_, advance := setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		return server.URL + "/Codex.dmg", false, nil
	})

	// Initial download populates the cache.
	body, _ := readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	assert.Equal(t, int32(0), headCalls.Load())
	assert.Equal(t, int32(1), getCalls.Load())

	// Within TTL, no upstream request is made at all.
	advance(6 * time.Hour)
	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	assert.Equal(t, int32(0), headCalls.Load())
	assert.Equal(t, int32(1), getCalls.Load())

	// After TTL expires, background HEAD confirms 304 Not Modified without re-downloading.
	advance(7 * time.Hour)
	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	waitForHomepageDownloadIdle(t, "codex", "macos-arm64")
	assert.Equal(t, int32(1), headCalls.Load())
	assert.Equal(t, int32(1), getCalls.Load())

	// If HEAD is unsupported (405), conditional GET receives 304 and skips re-download.
	mu.Lock()
	rejectHead = true
	mu.Unlock()
	advance(13 * time.Hour)
	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	waitForHomepageDownloadIdle(t, "codex", "macos-arm64")
	assert.Equal(t, int32(2), headCalls.Load())
	assert.Equal(t, int32(2), getCalls.Load())

	// If upstream errors while checking, the existing cached copy is still served.
	mu.Lock()
	rejectHead = false
	failUpstream = true
	mu.Unlock()
	advance(13 * time.Hour)
	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	waitForHomepageDownloadIdle(t, "codex", "macos-arm64")

	// Once upstream recovers with a new ETag, background refresh pulls v2 and subsequent downloads get v2.
	mu.Lock()
	failUpstream = false
	etag = `"v2"`
	payload = "codex-v2-new"
	mu.Unlock()
	advance(6 * time.Minute)
	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v1", body)
	waitForHomepageDownloadIdle(t, "codex", "macos-arm64")

	body, _ = readCachedHomepagePackage(t, "codex", "macos-arm64")
	assert.Equal(t, "codex-v2-new", body)
	assert.Equal(t, int32(3), getCalls.Load())
}

func TestOpenCachedHomepageDownloadDeduplicatesConcurrentFetches(t *testing.T) {
	var getCalls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		getCalls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		_, _ = w.Write([]byte("shared-installer-bytes"))
	}))
	defer server.Close()

	setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		return server.URL + "/Antigravity-x64.exe", true, nil
	})

	const callers = 5
	results := make([]string, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, _ := readCachedHomepagePackage(t, "antigravity", "windows-x64")
			results[i] = body
		}()
	}

	<-started
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()

	assert.Equal(t, int32(1), getCalls.Load())
	for _, body := range results {
		assert.Equal(t, "shared-installer-bytes", body)
	}
}

func TestOpenCachedHomepageDownloadRejectsTruncatedUpstreamTransfer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	}))
	defer server.Close()

	cacheDir, _ := setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		return server.URL + "/Claude-offline.msix", true, nil
	})

	pkg, err := OpenCachedHomepageDownload(t.Context(), "claude", "windows-x64")
	if err == nil {
		var reader io.Reader
		if pkg.File != nil {
			reader = pkg.File
		} else {
			reader = pkg.Stream
		}
		_, err = io.ReadAll(reader)
		_ = pkg.Close()
	}
	require.Error(t, err)
	waitForHomepageDownloadIdle(t, "claude", "windows-x64")

	_, metaErr := os.Stat(homepageDownloadMetaPath(cacheDir, "claude", "windows-x64"))
	assert.True(t, os.IsNotExist(metaErr), "truncated download must not commit cache metadata")
}

func TestOpenCachedHomepageDownloadColdStartStreamsBeforeUpstreamFinishes(t *testing.T) {
	var getCalls atomic.Int32
	releasePart2 := make(chan struct{})

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		getCalls.Add(1)
		w.Header().Set("Content-Length", "15")
		w.Header().Set("Content-Disposition", `attachment; filename="Claude-offline.msix"`)
		_, _ = w.Write([]byte("chunk-1-"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-releasePart2
		_, _ = w.Write([]byte("chunk-2"))
	}))
	defer server.Close()

	setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		return server.URL + "/Claude-offline.msix", true, nil
	})

	// First cold-start caller starts receiving bytes immediately before upstream finishes.
	pkg1, err := OpenCachedHomepageDownload(t.Context(), "claude", "windows-x64")
	require.NoError(t, err)
	defer pkg1.Close()
	require.NotNil(t, pkg1.Stream, "cold start should return a live tailing stream")
	assert.Equal(t, int64(15), pkg1.ContentLength)

	firstChunk := make([]byte, len("chunk-1-"))
	_, err = io.ReadFull(pkg1.Stream, firstChunk)
	require.NoError(t, err)
	assert.Equal(t, "chunk-1-", string(firstChunk))

	// A second caller that disconnects mid-download unblocks promptly without aborting cache fill.
	cancelCtx, cancel := context.WithCancel(t.Context())
	pkg2, err := OpenCachedHomepageDownload(cancelCtx, "claude", "windows-x64")
	require.NoError(t, err)
	firstChunk2 := make([]byte, len("chunk-1-"))
	_, err = io.ReadFull(pkg2.Stream, firstChunk2)
	require.NoError(t, err)
	cancel()
	_, readErr := pkg2.Stream.Read(make([]byte, 8))
	require.ErrorIs(t, readErr, context.Canceled)
	require.NoError(t, pkg2.Close())

	// Release the second half: caller 1 completes and the file is committed to disk cache.
	close(releasePart2)
	rest, err := io.ReadAll(pkg1.Stream)
	require.NoError(t, err)
	assert.Equal(t, "chunk-2", string(rest))
	waitForHomepageDownloadIdle(t, "claude", "windows-x64")

	// Subsequent download hits the committed disk cache directly as an *os.File.
	body, pkg3 := readCachedHomepagePackage(t, "claude", "windows-x64")
	assert.Equal(t, "chunk-1-chunk-2", body)
	assert.NotNil(t, pkg3.File)
	assert.Equal(t, int32(1), getCalls.Load())
}

func TestOpenCachedHomepageDownloadBacksOffFailedVersionedUpdateAndFallsBackToDiskCache(t *testing.T) {
	var v2Calls atomic.Int32
	var failV2 atomic.Bool
	var resolveErr atomic.Bool
	var activePath atomic.Value

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/app.msi":
			_, _ = w.Write([]byte("app-v1"))
		case "/v2/app.msi":
			v2Calls.Add(1)
			if failV2.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte("app-v2"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	activePath.Store("/v1/app.msi")
	cacheDir, advance := setupHomepageDownloadCacheTest(t, server, func(_ context.Context, provider, id string) (string, bool, error) {
		if resolveErr.Load() {
			return "", false, ErrHomepageDownloadNotFound
		}
		return server.URL + activePath.Load().(string), true, nil
	})

	// Cache v1 and simulate a leftover crashed .pkg.tmp file.
	body, _ := readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v1", body)
	staleTmp := filepath.Join(cacheDir, "ponyofish__windows-x64__12345_1.pkg.tmp")
	require.NoError(t, os.WriteFile(staleTmp, []byte("partial"), 0o600))

	// Even if metadata lookup fails (e.g. GitHub outage after restart), cached file is still served.
	resolveErr.Store(true)
	body, _ = readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v1", body)
	resolveErr.Store(false)

	// v2 appears but fails with 502: retry is backed off for 5 minutes instead of hammering upstream.
	activePath.Store("/v2/app.msi")
	failV2.Store(true)
	body, _ = readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v1", body)
	waitForHomepageDownloadIdle(t, "ponyofish", "windows-x64")
	assert.Equal(t, int32(1), v2Calls.Load())

	advance(1 * time.Minute)
	body, _ = readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v1", body)
	waitForHomepageDownloadIdle(t, "ponyofish", "windows-x64")
	assert.Equal(t, int32(1), v2Calls.Load(), "failed versioned update should respect retry backoff")

	// After backoff expires and upstream recovers, v2 is fetched and stale .pkg.tmp is cleaned up.
	failV2.Store(false)
	advance(5 * time.Minute)
	body, _ = readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v1", body)
	waitForHomepageDownloadIdle(t, "ponyofish", "windows-x64")

	body, _ = readCachedHomepagePackage(t, "ponyofish", "windows-x64")
	assert.Equal(t, "app-v2", body)
	assert.Equal(t, int32(2), v2Calls.Load())
	_, err := os.Stat(staleTmp)
	assert.True(t, os.IsNotExist(err), "stale .pkg.tmp should be cleaned up on successful refresh")
}
