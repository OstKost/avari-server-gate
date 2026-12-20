package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"avari-server-gate/internal/service"
)

func rawAWGInstall(t *testing.T, client *Client, token, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, client.BaseURL+"/amneziawg/install", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func TestHTTP_AWGInstallPausedAndStatus(t *testing.T) {
	srv, client, token := setupTestServer(t)
	awgMock := &testAmneziaWGCtrl{
		clients: make(map[string]*service.AmneziaWGClient),
		installResult: &service.AmneziaWGInstallResult{
			Success:         false,
			Message:         "AmneziaWG installation paused: server reboot is required.",
			Phase:           service.AWGInstallPhasePausedRebootRequired,
			RebootRequired:  true,
			ResumeAvailable: true,
			NextAction:      "Reboot the server, then retry AmneziaWG installation.",
		},
		statusOverride: &service.AmneziaWGStatus{
			Installed:       false,
			Interface:       "awg0",
			Port:            51820,
			Protocol:        "3.1",
			Clients:         []string{},
			InstallPhase:    service.AWGInstallPhasePausedRebootRequired,
			InstallMessage:  "AmneziaWG installation paused: server reboot is required.",
			RebootRequired:  true,
			ResumeAvailable: true,
			NextAction:      "Reboot the server, then retry AmneziaWG installation.",
		},
	}
	srv.adminSvc.SetAmneziaWGController(awgMock)

	resp, data := rawAWGInstall(t, client, token, `{"port":51820,"protocol":"3.1"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("paused install status = %d, body=%s", resp.StatusCode, data)
	}
	var result service.AmneziaWGInstallResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode paused response: %v", err)
	}
	if result.Success || result.Phase != service.AWGInstallPhasePausedRebootRequired ||
		!result.RebootRequired || !result.ResumeAvailable || !strings.Contains(result.NextAction, "Reboot") {
		t.Fatalf("unexpected paused response: %+v", result)
	}

	clientResult, err := client.InstallAmneziaWG(context.Background(), 51820, "3.1")
	if err != nil {
		t.Fatalf("client paused install: %v", err)
	}
	if clientResult == nil || clientResult.Phase != service.AWGInstallPhasePausedRebootRequired || !clientResult.RebootRequired || clientResult.Success {
		t.Fatalf("unexpected client paused result: %+v", clientResult)
	}

	status, err := client.GetAmneziaWGStatus(context.Background())
	if err != nil {
		t.Fatalf("GetAmneziaWGStatus: %v", err)
	}
	if status.InstallPhase != service.AWGInstallPhasePausedRebootRequired || !status.RebootRequired || !status.ResumeAvailable || status.NextAction == "" {
		t.Fatalf("unexpected paused status: %+v", status)
	}
}

func TestHTTP_AWGInstallErrorStatusCodes(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"in progress", service.ErrAWGInstallInProgress, http.StatusConflict, "AWG_INSTALL_IN_PROGRESS"},
		{"timeout", service.ErrAWGInstallTimeout, http.StatusGatewayTimeout, "AWG_INSTALL_TIMEOUT"},
		{"verification", service.ErrAWGInstallVerification, http.StatusInternalServerError, "AWG_INSTALL_VERIFICATION_FAILED"},
		{"generic", errors.New("installer failed"), http.StatusInternalServerError, "AWG_INSTALL_FAILED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, client, token := setupTestServer(t)
			awgMock := &testAmneziaWGCtrl{
				clients:    make(map[string]*service.AmneziaWGClient),
				installErr: tc.err,
				installResult: &service.AmneziaWGInstallResult{
					Phase: service.AWGInstallPhaseFailed,
				},
			}
			srv.adminSvc.SetAmneziaWGController(awgMock)
			resp, data := rawAWGInstall(t, client, token, `{}`)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", resp.StatusCode, tc.wantStatus, data)
			}
			var errResp ErrorResponse
			if err := json.Unmarshal(data, &errResp); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if errResp.Code != tc.wantCode {
				t.Fatalf("error code = %q, want %q, body=%s", errResp.Code, tc.wantCode, data)
			}
			if _, err := client.InstallAmneziaWG(context.Background(), 51820, "3.1"); err == nil || !strings.Contains(err.Error(), tc.wantCode) {
				t.Fatalf("client error = %v, want code %s", err, tc.wantCode)
			}
		})
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	d.deadline = deadline
	return nil
}

func TestAWGInstallExtendsWriteDeadline(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	srv.adminSvc.SetAmneziaWGController(&testAmneziaWGCtrl{clients: make(map[string]*service.AmneziaWGClient)})
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	wrapped := &responseWriterWrapper{ResponseWriter: rec, statusCode: http.StatusOK}
	req := httptest.NewRequest(http.MethodPost, "/v1/amneziawg/install", strings.NewReader(`{"port":51820,"protocol":"3.1"}`))
	before := time.Now()
	srv.handleInstallAmneziaWG(wrapped, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("install status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.deadline.IsZero() || rec.deadline.Before(before.Add(service.DefaultAWGInstallTimeout)) {
		t.Fatalf("install write deadline was not extended: %v", rec.deadline)
	}
}
