package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDamagedUserFileIsNeverOverwritten(t *testing.T) {
	c := Config{DataDir: t.TempDir()}
	bad := []byte(`{"repos": [ {"id":"mine" "url":"https://x.example/m.json"} ]}`) // missing comma
	os.WriteFile(c.path("repos.json"), bad, 0o644)
	if err := setSourceEnabled(c, "kindletweaks", false); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("setSourceEnabled: %v", err)
	}
	if err := removeUserSource(c, "mine"); err == nil {
		t.Error("removeUserSource must refuse")
	}
	if _, err := addUserSource(c, "https://example.com/manifest.json"); err == nil {
		t.Error("addUserSource must refuse")
	}
	if got, _ := os.ReadFile(c.path("repos.json")); !bytes.Equal(got, bad) {
		t.Errorf("the damaged file was changed: %s", got)
	}
}

func TestManifestReadIsCapped(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"manifest_version":2,"packages":{},"pad":"`))
		w.Write(bytes.Repeat([]byte("x"), 9<<20))
		w.Write([]byte(`"}`))
	}))
	defer srv.Close()
	old := httpClient
	httpClient = srv.Client()
	defer func() { httpClient = old }()
	c := Config{DataDir: t.TempDir()}
	if _, src := loadManifest(c, Repo{ID: "big", URL: srv.URL + "/m.json"}, true); src != "unavailable" {
		t.Errorf("an oversized manifest must not be accepted, got %s", src)
	}
}

func TestHTTPSOnlyRedirects(t *testing.T) {
	plain, _ := http.NewRequest("GET", "http://example.com/x", nil)
	secure, _ := http.NewRequest("GET", "https://example.com/x", nil)
	if httpsOnly(plain, nil) == nil {
		t.Error("a redirect to http must be refused")
	}
	if httpsOnly(secure, nil) != nil {
		t.Error("a redirect to https is fine")
	}
	if httpsOnly(secure, make([]*http.Request, 10)) == nil {
		t.Error("redirect loops must stop")
	}
}

func TestWriteAtomicConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "catalog.json")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			writeAtomic(p, bytes.Repeat([]byte{byte('a' + i%26)}, 50000))
		}(i)
	}
	wg.Wait()
	data, err := os.ReadFile(p)
	if err != nil || len(data) != 50000 || bytes.Count(data, data[:1]) != 50000 {
		t.Fatalf("file is not one complete write (len %d, err %v)", len(data), err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestRunBinReturnsWithBackgroundProgram(t *testing.T) {
	dir := t.TempDir()
	kpm := filepath.Join(dir, "kpm")
	os.WriteFile(kpm, []byte("#!/bin/sh\nsleep 20 &\necho done\n"), 0o755)
	c := Config{DataDir: filepath.Join(dir, "d"), KPMPath: kpm}
	os.MkdirAll(c.DataDir, 0o755)
	done := make(chan error, 1)
	go func() { _, err := runBin(c, false, nil, "install", "x"); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("runBin hung on a background program")
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestTimeoutMarksNetworkDown(t *testing.T) {
	netDown = false
	noteNetErr(&url.Error{Op: "Get", URL: "https://x", Err: timeoutErr{}})
	if !netDown {
		t.Error("a timeout should mark the network as down")
	}
	netDown = false
	noteNetErr(&url.Error{Op: "Get", URL: "https://x", Err: os.ErrNotExist})
	if netDown {
		t.Error("a quick failure (not a timeout) must not")
	}
}

func TestUpdateCheckIsReusedWithinFifteenMinutes(t *testing.T) {
	srv := fakeGitHub(t, "v5.0.0-alpha.2", makeZip(t, goodApp("5.0.0-alpha.2")), "auto")
	c := testEnv(t, "5.0.0-alpha.1", srv)
	if _, err := checkUpdateIfStale(c); err != nil {
		t.Fatal(err)
	}
	srv.Close() // a second check must not need GitHub
	info, err := checkUpdateIfStale(c)
	if err != nil || !info.Available || info.Latest != "5.0.0-alpha.2" {
		t.Fatalf("got %+v, %v", info, err)
	}
	if _, err := checkUpdate(c); err == nil {
		t.Error("the explicit check must still ask GitHub")
	}
}

func TestZenInstalledVersion(t *testing.T) {
	for _, tc := range []struct{ manifest, tag, want string }{
		{"1.2.0", "v1.2.0", "1.2.0"},
		{"v1.2.0", "1.3.0", "1.3.0"}, // version list ahead of the manifest: record what was installed
		{"1.2.0", "release-7", "1.2.0"},
		{"1.2.0", "", "1.2.0"},
	} {
		if got := zenInstalledVersion(tc.manifest, tc.tag); got != tc.want {
			t.Errorf("%+v -> %s", tc, got)
		}
	}
}

func TestLatestReleaseCacheIsRespected(t *testing.T) {
	c := Config{DataDir: t.TempDir()}
	os.MkdirAll(c.path("cache"), 0o755)
	now := time.Now().UTC().Format(time.RFC3339)
	os.WriteFile(c.path("cache", "latest.json"), []byte(`{"koreader":{"tag":"v1","at":"`+now+`"}}`), 0o644)
	old := httpClient
	httpClient = &http.Client{Transport: failTransport{t}}
	defer func() { httpClient = old }()
	e := DetectEntry{ID: "koreader", Name: "KOReader", Paths: []string{"koreader"}, LatestGitHub: "koreader/koreader"}
	if got := loadLatest(c, []DetectEntry{e}, true); got["koreader"] != "v1" {
		t.Errorf("got %v", got)
	}
}

type failTransport struct{ t *testing.T }

func (f failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Error("GitHub must not be asked again within the hour")
	return nil, http.ErrHandlerTimeout
}

func TestAutoUpdateSwitch(t *testing.T) {
	srv := fakeGitHub(t, "v5.0.0-alpha.2", makeZip(t, goodApp("5.0.0-alpha.2")), "auto")
	c := testEnv(t, "5.0.0-alpha.1", srv)
	if info, _ := checkUpdate(c); info.Auto {
		t.Fatal("automatic updates must be off by default")
	}
	if err := setAutoUpdate(c, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, c.path("update.json")), `"auto": true`) {
		t.Error("update.json should carry the setting")
	}
	if info, _ := checkUpdateIfStale(c); !info.Auto || !info.Available {
		t.Errorf("got %+v", info)
	}
	if err := setAutoUpdate(c, false); err != nil {
		t.Fatal(err)
	}
	if err := setAutoUpdate(c, false); err != nil {
		t.Error("switching off twice is fine")
	}
	if strings.Contains(read(t, c.path("update.json")), `"auto": true`) {
		t.Error("switched off but update.json still says on")
	}
}
