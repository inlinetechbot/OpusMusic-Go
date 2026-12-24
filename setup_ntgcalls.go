//go:build ignore

// setup_ntgcalls.go downloads the official ntgcalls v3.0.7 static library,
// C header, and Go CGO bindings from pytgcalls/ntgcalls so CGO_ENABLED=1 builds cleanly.
package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	ntgTag      = "v3.0.7"
	releaseURL  = "https://api.github.com/repos/pytgcalls/ntgcalls/releases/tags/" + ntgTag
	rawBaseURL  = "https://raw.githubusercontent.com/pytgcalls/ntgcalls/" + ntgTag + "/examples/go"
	contentsURL = "https://api.github.com/repos/pytgcalls/ntgcalls/contents/examples/go/ntgcalls?ref=" + ntgTag
)

type ghRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

type ghContent struct {
	Name        string `json:"name"`
	DownloadURL string `json:"download_url"`
}

func main() {
	start := time.Now()
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "setup_ntgcalls failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("ntgcalls %s setup complete in %v\n", ntgTag, time.Since(start).Round(time.Millisecond))
}

func run() error {
	if err := os.MkdirAll("ntgcalls", 0o755); err != nil {
		return err
	}

	if err := downloadBindings(); err != nil {
		return fmt.Errorf("bindings: %w", err)
	}
	if err := downloadStaticLib(); err != nil {
		return fmt.Errorf("static lib: %w", err)
	}
	if err := writeLinkFile(); err != nil {
		return fmt.Errorf("link.go: %w", err)
	}
	return nil
}

func downloadBindings() error {
	fmt.Println("Fetching ntgcalls Go bindings...")
	resp, err := http.Get(contentsURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github contents status %s", resp.Status)
	}

	var items []ghContent
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return err
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(items)+1)

	// Fetch glibc_compatibility.h at project root
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := fetchFile(rawBaseURL+"/glibc_compatibility.h", "glibc_compatibility.h"); err != nil {
			errCh <- err
		}
	}()

	for _, item := range items {
		if !strings.HasSuffix(item.Name, ".go") {
			continue
		}
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fetchFile(item.DownloadURL, filepath.Join("ntgcalls", item.Name)); err != nil {
				errCh <- err
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

func downloadStaticLib() error {
	goos := runtime.GOOS
	goarch := runtime.GOARCH
	switch goos {
	case "linux":
		if _, err := os.Stat("/etc/alpine-release"); err == nil {
			goos = "muslinux"
		}
	case "darwin":
		goos = "macos"
	}
	switch goarch {
	case "amd64":
		goarch = "x86_64"
	case "arm64":
		goarch = "arm64"
	}

	targetAsset := fmt.Sprintf("ntgcalls.%s-%s-static_libs.zip", goos, goarch)
	fmt.Printf("Looking for %s...\n", targetAsset)

	resp, err := http.Get(releaseURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("release fetch status %s", resp.Status)
	}

	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return err
	}

	var dlURL string
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, targetAsset) {
			dlURL = a.URL
			break
		}
	}
	if dlURL == "" {
		return fmt.Errorf("asset %s not found in %s", targetAsset, ntgTag)
	}

	zipPath := "ntgcalls.zip"
	if err := fetchFile(dlURL, zipPath); err != nil {
		return err
	}
	defer os.Remove(zipPath)

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		var dest string
		if base == "ntgcalls.h" {
			dest = filepath.Join("ntgcalls", "ntgcalls.h")
		} else if strings.HasPrefix(base, "libntgcalls.") || strings.HasPrefix(base, "ntgcalls.") {
			dest = base
		} else {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(dest)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		out.Close()
		if copyErr != nil {
			return copyErr
		}
		fmt.Printf("  extracted %s\n", dest)
	}
	return nil
}

func writeLinkFile() error {
	content := `package ntgcalls

/*
#cgo linux LDFLAGS: -L${SRCDIR}/.. -lntgcalls -lm -lz -lresolv
#cgo darwin LDFLAGS: -L${SRCDIR}/.. -lntgcalls -lc++ -lz -lbz2 -liconv -framework AVFoundation -framework AudioToolbox -framework CoreAudio -framework QuartzCore -framework CoreMedia -framework CoreImage -framework CoreVideo -framework VideoToolbox -framework AppKit -framework Metal -framework MetalKit -framework OpenGL -framework IOSurface -framework ScreenCaptureKit
#cgo windows LDFLAGS: -L${SRCDIR}/.. -lntgcalls
*/
import "C"
`
	return os.WriteFile(filepath.Join("ntgcalls", "link.go"), []byte(content), 0o644)
}

func fetchFile(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}
