package httpcheck

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

func assert(ok bool, message string) error {
	if !ok {
		return fmt.Errorf("%s", message)
	}
	return nil
}

func Drive(binPath string, env []string, dir, mode string, tokenHeader, tokenValue string, wantNoTokenCode int) (map[string]any, error) {
	cmd := exec.Command(binPath, "sidecar")
	cmd.Dir = dir
	cmd.Env = env
	outR, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start sidecar (%s): %w", mode, err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	urlRe := regexp.MustCompile(`http://127\.0\.0\.1:\d+`)
	listenRe := regexp.MustCompile(`\[sidecar\] listening on (127\.0\.0\.1:\d+)`)
	ch := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			line := sc.Text()
			if m := urlRe.FindString(line); m != "" {
				ch <- m
				return
			}
			if m := listenRe.FindStringSubmatch(line); len(m) >= 2 {
				ch <- "http://" + m[1]
				return
			}
		}
		close(ch)
	}()

	var baseURL string
	select {
	case baseURL = <-ch:
	case <-time.After(10 * time.Second):
		return nil, fmt.Errorf("sidecar (%s) timed out waiting for listen URL (stderr=%q)", mode, errBuf.String())
	}
	if baseURL == "" {
		return nil, fmt.Errorf("sidecar (%s) exited before printing listen URL (stderr=%q)", mode, errBuf.String())
	}

	client := &http.Client{Timeout: 5 * time.Second}
	respRoot, err := client.Get(baseURL + "/")
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) GET /: %w", mode, err)
	}
	rootBody, _ := io.ReadAll(respRoot.Body)
	_ = respRoot.Body.Close()
	if err := assert(respRoot.StatusCode == 200, fmt.Sprintf("sidecar (%s) GET / status=%d, want 200", mode, respRoot.StatusCode)); err != nil {
		return nil, err
	}

	if tokenValue == "" {
		tokRe := regexp.MustCompile(`<meta[^>]+name=["']agy-dart-token["'][^>]+content=["']([^"']+)["']`)
		m := tokRe.FindStringSubmatch(string(rootBody))
		if len(m) < 2 {
			return nil, fmt.Errorf("sidecar (%s) GET / missing CSRF meta agy-dart-token", mode)
		}
		tokenValue = m[1]
	}

	reqNoTok, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	rNoTok, err := client.Do(reqNoTok)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) POST /api/stats (no token): %w", mode, err)
	}
	_ = rNoTok.Body.Close()
	if err := assert(rNoTok.StatusCode == wantNoTokenCode, fmt.Sprintf("sidecar (%s) unauth POST /api/stats status=%d, want %d", mode, rNoTok.StatusCode, wantNoTokenCode)); err != nil {
		return nil, err
	}

	reqOK, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqOK.Header.Set(tokenHeader, tokenValue)
	reqOK.Header.Set("Content-Type", "application/json")
	rOK, err := client.Do(reqOK)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) POST /api/stats (with token): %w", mode, err)
	}
	statsBody, _ := io.ReadAll(rOK.Body)
	_ = rOK.Body.Close()
	if err := assert(rOK.StatusCode == 200, fmt.Sprintf("sidecar (%s) auth POST /api/stats status=%d (%s)", mode, rOK.StatusCode, string(statsBody))); err != nil {
		return nil, err
	}

	reqBadHost, _ := http.NewRequest("GET", baseURL+"/", nil)
	reqBadHost.Host = "evil.example.com"
	rBadHost, err := client.Do(reqBadHost)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Host check: %w", mode, err)
	}
	_ = rBadHost.Body.Close()
	if err := assert(rBadHost.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Host status=%d, want 403", mode, rBadHost.StatusCode)); err != nil {
		return nil, err
	}

	reqBadOrigin, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqBadOrigin.Header.Set("Origin", "http://evil.example.com")
	reqBadOrigin.Header.Set(tokenHeader, tokenValue)
	reqBadOrigin.Header.Set("Content-Type", "application/json")
	rBadOrigin, err := client.Do(reqBadOrigin)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Origin check: %w", mode, err)
	}
	_ = rBadOrigin.Body.Close()
	if err := assert(rBadOrigin.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Origin status=%d, want 403", mode, rBadOrigin.StatusCode)); err != nil {
		return nil, err
	}

	reqBadRef, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqBadRef.Header.Set("Referer", "http://evil.example.com/page")
	reqBadRef.Header.Set(tokenHeader, tokenValue)
	reqBadRef.Header.Set("Content-Type", "application/json")
	rBadRef, err := client.Do(reqBadRef)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) bad Referer check: %w", mode, err)
	}
	_ = rBadRef.Body.Close()
	if err := assert(rBadRef.StatusCode == 403, fmt.Sprintf("sidecar (%s) bad Referer status=%d, want 403", mode, rBadRef.StatusCode)); err != nil {
		return nil, err
	}

	reqCrossSite, _ := http.NewRequest("POST", baseURL+"/api/stats", strings.NewReader("{}"))
	reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCrossSite.Header.Set(tokenHeader, tokenValue)
	reqCrossSite.Header.Set("Content-Type", "application/json")
	rCrossSite, err := client.Do(reqCrossSite)
	if err != nil {
		return nil, fmt.Errorf("sidecar (%s) cross-site Sec-Fetch-Site check: %w", mode, err)
	}
	_ = rCrossSite.Body.Close()
	if err := assert(rCrossSite.StatusCode == 403, fmt.Sprintf("sidecar (%s) Sec-Fetch-Site status=%d, want 403", mode, rCrossSite.StatusCode)); err != nil {
		return nil, err
	}

	queryTokStatus := 0
	if mode == "sidecar-app" {
		reqQTok, _ := http.NewRequest("POST", baseURL+"/api/stats?token="+tokenValue, strings.NewReader("{}"))
		reqQTok.Header.Set("Content-Type", "application/json")
		rQTok, err := client.Do(reqQTok)
		if err != nil {
			return nil, fmt.Errorf("sidecar (%s) ?token= check: %w", mode, err)
		}
		_ = rQTok.Body.Close()
		queryTokStatus = rQTok.StatusCode
		if err := assert(rQTok.StatusCode == 200, fmt.Sprintf("sidecar (%s) ?token= POST /api/stats status=%d, want 200", mode, rQTok.StatusCode)); err != nil {
			return nil, err
		}
	}

	if err := assert(errBuf.Len() == 0, fmt.Sprintf("sidecar (%s) stderr non-zero (%d B): %q", mode, errBuf.Len(), errBuf.String())); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":           "PASS",
		"mode":             mode,
		"baseUrl":          baseURL,
		"rootStatus":       respRoot.StatusCode,
		"noTokenStatus":    rNoTok.StatusCode,
		"authedStatus":     rOK.StatusCode,
		"queryTokenStatus": queryTokStatus,
		"badHostStatus":    rBadHost.StatusCode,
		"badOriginStatus":  rBadOrigin.StatusCode,
		"badRefererStatus": rBadRef.StatusCode,
		"crossSiteStatus":  rCrossSite.StatusCode,
		"stderrByteLength": errBuf.Len(),
	}, nil
}
