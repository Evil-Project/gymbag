package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallScriptSyncAndSyntax(t *testing.T) {
	rootPath := filepath.Join("..", "..", "install.sh")
	docsPath := filepath.Join("..", "..", "docs", "public", "install.sh")

	rootInfo, rootErr := os.Lstat(rootPath)
	docsInfo, docsErr := os.Lstat(docsPath)

	if os.IsNotExist(rootErr) && os.IsNotExist(docsErr) {
		t.Skip("install.sh not present in filtered build tree")
	}
	if rootErr != nil {
		t.Fatalf("stat %s: %v", rootPath, rootErr)
	}
	if docsErr != nil {
		t.Fatalf("stat %s: %v", docsPath, docsErr)
	}

	for _, tc := range []struct {
		path string
		info os.FileInfo
	}{
		{rootPath, rootInfo},
		{docsPath, docsInfo},
	} {
		mode := tc.info.Mode()
		if mode&os.ModeSymlink != 0 {
			t.Fatalf("%s must be a regular file, not a symlink", tc.path)
		}
		if !mode.IsRegular() {
			t.Fatalf("%s must be a regular file (mode=%v)", tc.path, mode)
		}
		if runtime.GOOS != "windows" && mode&0o111 == 0 {
			t.Fatalf("%s must be executable (mode=%v)", tc.path, mode)
		}
	}

	rootBytes, err := os.ReadFile(rootPath)
	if err != nil {
		t.Fatalf("read %s: %v", rootPath, err)
	}
	docsBytes, err := os.ReadFile(docsPath)
	if err != nil {
		t.Fatalf("read %s: %v", docsPath, err)
	}
	if !bytes.Equal(rootBytes, docsBytes) {
		t.Fatalf("%s and %s differ; keep them byte-for-byte identical", rootPath, docsPath)
	}

	if runtime.GOOS != "windows" {
		cmd := exec.Command("sh", "-n", rootPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sh -n %s failed: %v\n%s", rootPath, err, out)
		}
	}
}

func TestInstallScriptEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell installer test skipped on Windows")
	}
	for _, bin := range []string{"sh", "curl", "tar"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not available: %v", bin, err)
		}
	}

	scriptPath := filepath.Join("..", "..", "install.sh")
	scriptBytes, err := os.ReadFile(scriptPath)
	if os.IsNotExist(err) {
		t.Skip("install.sh not present in filtered build tree")
	}
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}

	archiveName := fmt.Sprintf("gymbag_9.9.9_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archiveBytes := buildTestTarGz(t, "gymbag", "#!/bin/sh\necho \"gymbag v9.9.9\"\n")
	sum := sha256.Sum256(archiveBytes)
	validSHA := hex.EncodeToString(sum[:])

	mux := http.NewServeMux()
	registerReleaseRoutes(mux, "", archiveName, archiveBytes, validSHA)
	registerReleaseRoutes(mux, "/bad", archiveName, archiveBytes, strings.Repeat("0", 64))

	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Run("help", func(t *testing.T) {
		cmd := exec.Command("sh", scriptPath, "--help")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("--help failed: %v\n%s", err, out)
		}
		text := string(out)
		if !strings.Contains(text, "https://gymbag.evilneuro.org/install.sh") {
			t.Fatalf("--help output missing custom domain URL:\n%s", text)
		}
		if !strings.Contains(text, "https://raw.githubusercontent.com/Evil-Project/gymbag/main/install.sh") {
			t.Fatalf("--help output missing raw GitHub URL:\n%s", text)
		}
	})

	t.Run("dry_run", func(t *testing.T) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", scriptPath,
			"--dry-run",
			"--version", "9.9.9",
			"--bin-dir", binDir,
			"--base-url", srv.URL,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("--dry-run failed: %v\n%s", err, out)
		}
		text := string(out)
		wantURL := srv.URL + "/releases/download/v9.9.9/" + archiveName
		if !strings.Contains(text, "v9.9.9") || !strings.Contains(text, wantURL) {
			t.Fatalf("unexpected --dry-run output:\n%s", text)
		}
		if _, err := os.Stat(filepath.Join(binDir, "gymbag")); !os.IsNotExist(err) {
			t.Fatalf("expected no binary written during --dry-run, stat err=%v", err)
		}
	})

	t.Run("explicit_version_install", func(t *testing.T) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", scriptPath,
			"--version", "9.9.9",
			"--bin-dir", binDir,
			"--base-url", srv.URL,
			"--no-setcap",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("install failed: %v\n%s", err, out)
		}
		verifyInstalledBinary(t, filepath.Join(binDir, "gymbag"), "gymbag v9.9.9")
	})

	t.Run("latest_redirect_install", func(t *testing.T) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", scriptPath,
			"--bin-dir", binDir,
			"--base-url", srv.URL,
			"--no-setcap",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("latest redirect install failed: %v\n%s", err, out)
		}
		verifyInstalledBinary(t, filepath.Join(binDir, "gymbag"), "gymbag v9.9.9")
	})

	t.Run("piped_stdin_install", func(t *testing.T) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", "-s", "--",
			"--version", "v9.9.9",
			"--bin-dir", binDir,
			"--base-url", srv.URL,
			"--no-setcap",
		)
		cmd.Stdin = bytes.NewReader(scriptBytes)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("piped stdin install failed: %v\n%s", err, out)
		}
		verifyInstalledBinary(t, filepath.Join(binDir, "gymbag"), "gymbag v9.9.9")
	})

	t.Run("checksum_mismatch_rejected", func(t *testing.T) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", scriptPath,
			"--version", "9.9.9",
			"--bin-dir", binDir,
			"--base-url", srv.URL+"/bad",
			"--no-setcap",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected checksum mismatch failure, got success:\n%s", out)
		}
		if _, statErr := os.Stat(filepath.Join(binDir, "gymbag")); !os.IsNotExist(statErr) {
			t.Fatalf("expected no binary installed on checksum failure, stat err=%v", statErr)
		}
	})
}

// With an HTTPS release URL the installer must not follow a redirect to plain HTTP, where the archive and its
// checksum could both be replaced in transit. curl refuses such redirects itself; GNU wget follows them, so the
// installer checks wget's response log and fails.
func TestInstallScriptWgetRejectsRedirectsOffHTTPS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell installer test skipped on Windows")
	}
	if out, err := exec.Command("wget", "--version").Output(); err != nil || !strings.Contains(string(out), "GNU Wget 1.") {
		t.Skip("GNU Wget 1.x not available")
	}
	scriptPath, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(scriptPath); os.IsNotExist(err) {
		t.Skip("install.sh not present in filtered build tree")
	}

	archiveName := fmt.Sprintf("gymbag_9.9.9_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archiveBytes := buildTestTarGz(t, "gymbag", "#!/bin/sh\necho \"gymbag v9.9.9\"\n")
	sum := sha256.Sum256(archiveBytes)
	checksum := hex.EncodeToString(sum[:])

	plainMux := http.NewServeMux()
	registerReleaseRoutes(plainMux, "", archiveName, archiveBytes, checksum)
	plain := httptest.NewServer(plainMux)
	defer plain.Close()

	tlsMux := http.NewServeMux()
	registerReleaseRoutes(tlsMux, "/assets", archiveName, archiveBytes, checksum)
	for _, file := range []string{archiveName, "checksums.txt"} {
		file := file
		// A redirect that stays on HTTPS is fine (GitHub sends release downloads to another HTTPS host).
		tlsMux.HandleFunc("/good/releases/download/v9.9.9/"+file, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/assets/releases/download/v9.9.9/"+file, http.StatusFound)
		})
		tlsMux.HandleFunc("/downgrade/releases/download/v9.9.9/"+file, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, plain.URL+"/releases/download/v9.9.9/"+file, http.StatusFound)
		})
	}
	secure := httptest.NewTLSServer(tlsMux)
	defer secure.Close()

	tmp := t.TempDir()
	caFile := filepath.Join(tmp, "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	wgetrc := filepath.Join(tmp, "wgetrc")
	if err := os.WriteFile(wgetrc, []byte("ca_certificate = "+caFile+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+pathWithout(t, "curl"), "WGETRC="+wgetrc, "HOME="+tmp)

	run := func(base string) (string, string, error) {
		binDir := t.TempDir()
		cmd := exec.Command("sh", scriptPath, "--version", "9.9.9", "--bin-dir", binDir, "--base-url", base, "--no-setcap")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), binDir, err
	}

	out, binDir, err := run(secure.URL + "/good")
	if err != nil {
		t.Fatalf("wget install over HTTPS failed: %v\n%s", err, out)
	}
	verifyInstalledBinary(t, filepath.Join(binDir, "gymbag"), "gymbag v9.9.9")

	// A failed download shows the downloader's own error instead of exiting silently.
	if out, _, err := run(secure.URL + "/missing"); err == nil || !strings.Contains(out, "404") {
		t.Fatalf("a missing release must fail with wget's 404 error, err=%v:\n%s", err, out)
	}

	out, binDir, err = run(secure.URL + "/downgrade")
	if err == nil {
		t.Fatalf("installer followed a redirect from HTTPS to HTTP:\n%s", out)
	}
	if !strings.Contains(out, "redirected away from HTTPS") {
		t.Fatalf("missing the downgrade error:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(binDir, "gymbag")); !os.IsNotExist(statErr) {
		t.Fatalf("binary installed despite the downgrade, stat err=%v", statErr)
	}
}

// pathWithout returns a PATH value with every command on the current PATH except hide, so the installer falls back
// to another download tool.
func pathWithout(t *testing.T, hide ...string) string {
	t.Helper()
	dir := t.TempDir()
	seen := make(map[string]bool, len(hide))
	for _, h := range hide {
		seen[h] = true
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		entries, err := os.ReadDir(p)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if name := e.Name(); !seen[name] {
				seen[name] = true
				_ = os.Symlink(filepath.Join(p, name), filepath.Join(dir, name))
			}
		}
	}
	return dir
}

func registerReleaseRoutes(mux *http.ServeMux, prefix, archiveName string, archiveBytes []byte, checksum string) {
	mux.HandleFunc(prefix+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, prefix+"/releases/tag/v9.9.9", http.StatusFound)
	})
	mux.HandleFunc(prefix+"/releases/tag/v9.9.9", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc(prefix+"/releases/download/v9.9.9/"+archiveName, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archiveBytes)
	})
	mux.HandleFunc(prefix+"/releases/download/v9.9.9/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s  %s\n", checksum, archiveName)
	})
}

func buildTestTarGz(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	hdr := &tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(content)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	return buf.Bytes()
}

func verifyInstalledBinary(t *testing.T, binPath, wantOut string) {
	t.Helper()
	info, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat %s: %v", binPath, err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("installed binary %s is not executable (mode=%v)", binPath, info.Mode())
	}
	out, err := exec.Command(binPath, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("run %s version: %v\n%s", binPath, err, out)
	}
	if got := strings.TrimSpace(string(out)); got != wantOut {
		t.Fatalf("got %q, want %q", got, wantOut)
	}
}
