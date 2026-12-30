package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/hosthealth"
	"avari-server-gate/internal/service"
)

// handleCapabilities advertises protocol contracts, independently of release version.
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	s.handleCapabilitiesWithCredentials(w, r)
}

func (s *Server) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.adminSvc.GetStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	reply := struct {
		*service.StatusResult
		HostHealth *hosthealth.Sample `json:"host_health,omitempty"`
	}{StatusResult: status}
	if s.cfg.HostSample != nil {
		reply.HostHealth = s.cfg.HostSample()
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) handleInstallMita(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DebPath string `json:"deb_path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	ver, err := s.adminSvc.InstallMita(r.Context(), req.DebPath)
	if err != nil {
		if errors.Is(err, service.ErrAlreadyInstalled) {
			writeJSON(w, http.StatusOK, map[string]any{
				"success": true,
				"version": ver,
				"message": "mita is already installed with expected version",
			})
			return
		}
		if errors.Is(err, service.ErrChecksumMismatch) || errors.Is(err, service.ErrUnsupportedOS) || errors.Is(err, service.ErrUnsupportedVersion) {
			writeError(w, http.StatusBadRequest, "INSTALLATION_REJECTED", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "INSTALLATION_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"version": ver,
		"message": "mita package installed successfully",
	})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.adminSvc.GetConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "LOAD_CONFIG_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handlePreviewConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Patch map[string]any `json:"patch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON payload in request body")
		return
	}
	if req.Patch == nil {
		req.Patch = make(map[string]any)
	}

	preview, err := s.adminSvc.PreviewConfig(r.Context(), req.Patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, "PREVIEW_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleApplyConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BaseRevision string         `json:"base_revision"`
		Config       map[string]any `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON payload in request body")
		return
	}
	if req.Config == nil {
		writeError(w, http.StatusBadRequest, "MISSING_CONFIG", "config field is required")
		return
	}

	res, err := s.adminSvc.ApplyConfig(r.Context(), req.BaseRevision, req.Config)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			writeError(w, http.StatusConflict, "CONFLICT", err.Error())
			return
		}
		if errors.Is(err, domain.ErrValidationFailed) {
			writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "APPLY_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.adminSvc.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users": users,
	})
}

func (s *Server) handleAddUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string `json:"name"`
		Password        string `json:"password"`
		AllowPrivateIP  *bool  `json:"allowPrivateIP"`
		AllowLoopbackIP *bool  `json:"allowLoopbackIP"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid request body")
		return
	}
	if req.Name == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "name and password are required")
		return
	}

	rev, err := s.adminSvc.AddUser(r.Context(), req.Name, req.Password, req.AllowPrivateIP, req.AllowLoopbackIP)
	if err != nil {
		if errors.Is(err, domain.ErrUserAlreadyExists) {
			writeError(w, http.StatusConflict, "USER_EXISTS", err.Error())
			return
		}
		if errors.Is(err, domain.ErrValidationFailed) {
			writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "ADD_USER_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"success":  true,
		"name":     req.Name,
		"revision": rev,
	})
}

func (s *Server) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "username path parameter is required")
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "password is required")
		return
	}

	rev, err := s.adminSvc.ResetUserPassword(r.Context(), name, req.Password)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "RESET_PASSWORD_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"name":     name,
		"revision": rev,
	})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "username path parameter is required")
		return
	}

	rev, err := s.adminSvc.DeleteUser(r.Context(), name)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "DELETE_USER_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"name":     name,
		"revision": rev,
	})
}

func (s *Server) handleServiceControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "action is required (start, stop, restart)")
		return
	}

	res, err := s.adminSvc.ControlService(r.Context(), req.Action)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	lines := 100
	if lStr := r.URL.Query().Get("lines"); lStr != "" {
		if n, err := strconv.Atoi(lStr); err == nil && n > 0 {
			lines = n
		}
	}

	logs, err := s.adminSvc.GetLogs(r.Context(), lines)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "LOGS_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"lines": logs,
	})
}

func (s *Server) handleExportProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		ServerHost string `json:"server_host"`
		ServerPort int    `json:"server_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "username and password are required")
		return
	}

	profile, err := s.adminSvc.ExportProfile(r.Context(), req.Username, req.Password, req.ServerHost, req.ServerPort)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidPassword) {
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Введённый пароль не соответствует сохранённому хешу")
			return
		}
		if errors.Is(err, domain.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Пользователь не найден")
			return
		}
		writeError(w, http.StatusBadRequest, "EXPORT_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) handleExportBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		ServerHost string `json:"server_host"`
		ServerPort int    `json:"server_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "username and password are required")
		return
	}

	bundle, err := s.adminSvc.ExportMultiProtocolBundle(r.Context(), req.Username, req.Password, req.ServerHost, req.ServerPort)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidPassword) {
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Введённый пароль не соответствует сохранённому хешу")
			return
		}
		if errors.Is(err, domain.ErrUserNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Пользователь не найден")
			return
		}
		writeError(w, http.StatusBadRequest, "EXPORT_FAILED", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, bundle)
}

// --- Hysteria 2 Handlers ---

func (s *Server) handleInstallHysteria(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	ver, err := s.adminSvc.InstallHysteria(r.Context(), req.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HYSTERIA_INSTALL_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"version": ver,
		"message": "Hysteria 2 installed successfully",
	})
}

func (s *Server) handleGetHysteriaConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.adminSvc.GetHysteriaConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HYSTERIA_CONFIG_FAILED", err.Error())
		return
	}
	cfg.Password = ""
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveHysteriaConfig(w http.ResponseWriter, r *http.Request) {
	var cfg service.HysteriaConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid request body")
		return
	}
	if err := s.adminSvc.SaveHysteriaConfig(r.Context(), &cfg); err != nil {
		writeError(w, http.StatusBadRequest, "SAVE_CONFIG_FAILED", err.Error())
		return
	}
	if err := s.adminSvc.ControlHysteriaService(r.Context(), "restart"); err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", "Hysteria configuration saved but restart failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Hysteria 2 configuration saved and service restarted",
	})
}

func (s *Server) handleHysteriaServiceControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "action is required (start, stop, restart)")
		return
	}
	if err := s.adminSvc.ControlHysteriaService(r.Context(), req.Action); err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("Hysteria service action %q completed", req.Action),
	})
}

func (s *Server) handleExportHysteria(w http.ResponseWriter, r *http.Request) {
	exp, err := s.adminSvc.ExportHysteriaClient(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "EXPORT_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, exp)
}

// --- AmneziaWG Handlers ---

func (s *Server) handleInstallAmneziaWG(w http.ResponseWriter, r *http.Request) {
	// The daemon has a 15s default write timeout for regular API calls. An AWG
	// install legitimately runs for minutes; keep the connection open long
	// enough to deliver the final result instead of returning an empty reply.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(service.ConfiguredAWGInstallTimeout() + 2*time.Minute))
	var req struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Port <= 0 {
		req.Port = 51820
	}
	if req.Protocol == "" {
		req.Protocol = "3.1"
	}

	result, err := s.adminSvc.InstallAmneziaWG(r.Context(), req.Port, req.Protocol)
	if err != nil {
		message := err.Error()
		if result != nil && result.Message != "" {
			message = result.Message
		}
		switch {
		case errors.Is(err, service.ErrAWGInstallInProgress):
			writeError(w, http.StatusConflict, "AWG_INSTALL_IN_PROGRESS", message)
		case errors.Is(err, service.ErrAWGInstallTimeout):
			writeError(w, http.StatusGatewayTimeout, "AWG_INSTALL_TIMEOUT", message)
		case errors.Is(err, service.ErrAWGInstallVerification):
			writeError(w, http.StatusInternalServerError, "AWG_INSTALL_VERIFICATION_FAILED", message)
		default:
			writeError(w, http.StatusInternalServerError, "AWG_INSTALL_FAILED", message)
		}
		return
	}
	status := http.StatusOK
	if result != nil && result.Phase == service.AWGInstallPhasePausedRebootRequired {
		status = http.StatusAccepted
	}
	if result == nil {
		result = &service.AmneziaWGInstallResult{Success: false, Message: "AmneziaWG installation state is unavailable", Phase: service.AWGInstallPhaseFailed}
	}
	writeJSON(w, status, result)
}

func (s *Server) handleGetAmneziaWGStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.adminSvc.GetAmneziaWGStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AWG_STATUS_FAILED", err.Error())
		return
	}
	if status.Clients == nil {
		status.Clients = []string{}
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleListAmneziaWGClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.adminSvc.ListAmneziaWGClients(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "AWG_LIST_FAILED", err.Error())
		return
	}
	if clients == nil {
		clients = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"clients": clients,
	})
}

func (s *Server) handleAddAmneziaWGClient(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "name is required")
		return
	}

	client, err := s.adminSvc.AddAmneziaWGClient(r.Context(), req.Name)
	if err != nil {
		writeAWGClientError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, client)
}

func (s *Server) handleGetAmneziaWGClient(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "name path parameter is required")
		return
	}
	client, err := s.adminSvc.GetAmneziaWGClient(r.Context(), name)
	if err != nil {
		writeAWGClientError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, client)
}

func (s *Server) handleDeleteAmneziaWGClient(w http.ResponseWriter, r *http.Request) {
	if err := s.adminSvc.DeleteAmneziaWGClient(r.Context(), r.PathValue("name")); err != nil {
		writeAWGClientError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeAWGClientError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidAWGClient):
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
	case errors.Is(err, service.ErrAWGClientNotFound):
		writeError(w, http.StatusNotFound, "CLIENT_NOT_FOUND", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "AWG_CLIENT_OPERATION_FAILED", "AmneziaWG client state could not be verified")
	}
}

func (s *Server) handleAmneziaWGServiceControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "action is required (start, stop, restart)")
		return
	}
	if err := s.adminSvc.ControlAmneziaWGService(r.Context(), req.Action); err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("AmneziaWG service action %q completed", req.Action),
	})
}

// --- VLESS + Reality Handlers ---

func (s *Server) handleGetVlessStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.adminSvc.GetVlessStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "VLESS_STATUS_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleInstallVless(w http.ResponseWriter, r *http.Request) {
	msg, err := s.adminSvc.InstallVless(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "VLESS_INSTALL_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": msg,
	})
}

func (s *Server) handleGetVlessConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.adminSvc.GetVlessConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "LOAD_CONFIG_FAILED", err.Error())
		return
	}
	cfg.PrivateKey = ""
	cfg.UUID = ""
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveVlessConfig(w http.ResponseWriter, r *http.Request) {
	var cfg service.VlessConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid request body")
		return
	}
	if err := s.adminSvc.SaveVlessConfig(r.Context(), &cfg); err != nil {
		writeError(w, http.StatusBadRequest, "SAVE_CONFIG_FAILED", err.Error())
		return
	}
	if err := s.adminSvc.ControlVlessService(r.Context(), "restart"); err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", "VLESS configuration saved but restart failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "VLESS configuration saved and service restarted",
	})
}

func (s *Server) handleVlessServiceControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "action is required (start, stop, restart)")
		return
	}
	if err := s.adminSvc.ControlVlessService(r.Context(), req.Action); err != nil {
		writeError(w, http.StatusInternalServerError, "SERVICE_ACTION_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("VLESS service action %q completed", req.Action),
	})
}

func (s *Server) handleExportVless(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	host := r.URL.Query().Get("host")
	exp, err := s.adminSvc.ExportVlessClient(r.Context(), username, host)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "EXPORT_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, exp)
}

func (s *Server) handleListVlessClients(w http.ResponseWriter, r *http.Request) {
	names, err := s.adminSvc.ListVlessClients(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "VLESS_CLIENTS_FAILED", "Unable to list clients")
		return
	}
	if names == nil {
		names = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": names})
}
func (s *Server) handleAddVlessClient(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.Name == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "name required")
		return
	}
	p, err := s.adminSvc.AddVlessClient(r.Context(), req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VLESS_CLIENT_FAILED", "Unable to create client")
		return
	}
	writeJSON(w, http.StatusCreated, p)
}
func (s *Server) handleGetVlessClient(w http.ResponseWriter, r *http.Request) {
	p, err := s.adminSvc.GetVlessClient(r.Context(), r.PathValue("name"))
	if errors.Is(err, service.ErrVlessClientNotFound) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Client not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "VLESS_CLIENT_FAILED", "Unable to read client")
		return
	}
	writeJSON(w, http.StatusOK, p)
}
func (s *Server) handleDeleteVlessClient(w http.ResponseWriter, r *http.Request) {
	err := s.adminSvc.DeleteVlessClient(r.Context(), r.PathValue("name"))
	if errors.Is(err, service.ErrVlessClientNotFound) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Client not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "VLESS_CLIENT_FAILED", "Unable to delete client")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The planner is explicitly read-only. Commit remains disabled until crash recovery
// and mutual exclusion with the legacy writer are implemented and verified.
func (s *Server) handlePrepareVlessMigration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "source is required")
		return
	}
	plan, err := s.adminSvc.PrepareVlessMigration(r.Context(), req.Source)
	if errors.Is(err, service.ErrMigrationSource) {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported source")
		return
	}
	if errors.Is(err, service.ErrMigrationConflict) {
		writeJSON(w, http.StatusConflict, plan)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "MIGRATION_PREPARE_FAILED", "Migration preparation failed")
		return
	}
	writeJSON(w, http.StatusOK, plan)
}
func (s *Server) handleCommitVlessMigration(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusServiceUnavailable, "MIGRATION_DISABLED", "Commit unavailable until crash recovery and legacy writer exclusion are supported")
}
