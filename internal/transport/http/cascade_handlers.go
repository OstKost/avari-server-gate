package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"avari-server-gate/internal/service"
)

type cascadeListResponse struct {
	Generation uint64             `json:"generation"`
	Cascades   []cascadeListEntry `json:"cascades"`
}

type cascadeListEntry struct {
	service.Cascade
	SplitStatus *service.AWGSplitStatus `json:"split_status,omitempty"`
}

func decodeCascadeRequest(r *http.Request, out any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}

func cascadeProtocolFromPath(r *http.Request) (service.CascadeProtocol, bool) {
	protocol := service.CascadeProtocol(r.PathValue("protocol"))
	if !protocol.Valid() {
		return "", false
	}
	return protocol, true
}

func writeCascadeOperationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrCascadeInvalid):
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
	case errors.Is(err, service.ErrCascadeNotConfigured):
		writeError(w, http.StatusNotFound, "CASCADE_NOT_FOUND", err.Error())
	case errors.Is(err, service.ErrCascadeOperationConflict),
		errors.Is(err, service.ErrCascadeVersionConflict),
		errors.Is(err, service.ErrCascadeStateConflict),
		errors.Is(err, service.ErrCascadeRecoveryRequired),
		errors.Is(err, service.ErrCascadeExitUnavailable),
		errors.Is(err, service.ErrCascadeExitNotHealthy),
		errors.Is(err, service.ErrCascadeStateBusy):
		writeError(w, http.StatusConflict, "CASCADE_CONFLICT", err.Error())
	case errors.Is(err, service.ErrCascadeActuationUnavailable),
		errors.Is(err, service.ErrCascadeProbeUnavailable):
		writeError(w, http.StatusServiceUnavailable, "CASCADE_UNAVAILABLE", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "CASCADE_OPERATION_FAILED", "cascade operation could not be confirmed")
	}
}

func (s *Server) cascadeController(w http.ResponseWriter) *service.CascadeController {
	ctrl := s.adminSvc.CascadeController()
	if ctrl == nil {
		writeError(w, http.StatusServiceUnavailable, "CASCADE_UNAVAILABLE", "cascade controller is unavailable")
	}
	return ctrl
}

func (s *Server) handleListCascades(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	state, err := ctrl.List()
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	entries := make([]cascadeListEntry, 0, len(state.Cascades))
	for _, cascade := range state.Cascades {
		entry := cascadeListEntry{Cascade: cascade}
		if cascade.Protocol == service.CascadeProtocolAmneziaWG && s.split != nil {
			status := s.split.Observe(r.Context(), ctrl)
			entry.SplitStatus = &status
		}
		entries = append(entries, entry)
	}
	writeJSON(w, http.StatusOK, cascadeListResponse{Generation: state.Generation, Cascades: entries})
}

func (s *Server) handleGetCascade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	protocol, ok := cascadeProtocolFromPath(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported cascade protocol")
		return
	}
	cascade, err := ctrl.ObserveCascade(protocol)
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cascade)
}

func (s *Server) handleApplyCascade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	protocol, ok := cascadeProtocolFromPath(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported cascade protocol")
		return
	}
	var req struct {
		OperationID  string                       `json:"operation_id"`
		Version      uint64                       `json:"version"`
		Exits        []service.CascadeExit        `json:"exits"`
		HealthPolicy *service.CascadeHealthPolicy `json:"health_policy,omitempty"`
		SplitPolicy  *service.CascadeSplitPolicy  `json:"split_policy,omitempty"`
	}
	if err := decodeCascadeRequest(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "invalid cascade request")
		return
	}
	cascade, err := ctrl.ApplyCascade(req.OperationID, protocol, service.CascadeApplySpec{
		Version:      req.Version,
		Exits:        req.Exits,
		HealthPolicy: req.HealthPolicy,
		SplitPolicy:  req.SplitPolicy,
	})
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cascade)
}

func (s *Server) handleSwitchCascade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	protocol, ok := cascadeProtocolFromPath(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported cascade protocol")
		return
	}
	var req struct {
		OperationID string `json:"operation_id"`
		Version     uint64 `json:"version"`
		TargetExit  string `json:"target_exit"`
		Force       bool   `json:"force"`
	}
	if err := decodeCascadeRequest(r, &req); err != nil || req.OperationID == "" || req.Version == 0 || req.TargetExit == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "operation_id, version and target_exit are required")
		return
	}
	cascade, err := ctrl.ManualSwitchOperation(r.Context(), req.OperationID, protocol, req.TargetExit, req.Force, req.Version)
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cascade)
}

func (s *Server) handleBlockCascade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	protocol, ok := cascadeProtocolFromPath(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported cascade protocol")
		return
	}
	var req struct {
		OperationID string `json:"operation_id"`
		Version     uint64 `json:"version"`
	}
	if err := decodeCascadeRequest(r, &req); err != nil || req.OperationID == "" || req.Version == 0 {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "operation_id and version are required")
		return
	}
	cascade, err := ctrl.BlockOperation(r.Context(), req.OperationID, protocol, req.Version)
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cascade)
}

func (s *Server) handleRefreshCascade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctrl := s.cascadeController(w)
	if ctrl == nil {
		return
	}
	protocol, ok := cascadeProtocolFromPath(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unsupported cascade protocol")
		return
	}
	var req struct {
		OperationID string `json:"operation_id"`
		Version     uint64 `json:"version"`
	}
	if err := decodeCascadeRequest(r, &req); err != nil || req.OperationID == "" || req.Version == 0 {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "operation_id and version are required")
		return
	}
	cascade, err := ctrl.RefreshOperation(r.Context(), req.OperationID, protocol, req.Version)
	if err != nil {
		writeCascadeOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cascade)
}
