package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

const (
	DefaultExportTTL        = 5 * time.Minute
	DefaultExportMaxEntries = 64
)

var errMCPExportInvalid = errors.New("invalid mcp export artifact")

// MCPExportArtifact — одноразовый артефакт экспорта конфигурации и QR.
// Хранится только в памяти процесса CP и затирается при потреблении/истечении.
type MCPExportArtifact struct {
	ID          string
	ActorID     string
	ProfileID   string
	Filename    string
	ContentType string
	Format      string
	Config      []byte
	QRPNG       []byte
	QRAvailable bool
	Size        int
	SHA256      string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

type MCPExportMeta struct {
	ID          string
	ProfileID   string
	Filename    string
	ContentType string
	Format      string
	Size        int
	SHA256      string
	QRAvailable bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

type storedMCPExport struct {
	meta   MCPExportMeta
	actor  string
	config []byte
	qr     []byte
}

type MCPExportStore struct {
	mu    sync.Mutex
	ttl   time.Duration
	max   int
	items map[string]*storedMCPExport
}

func NewDefaultMCPExportStore() *MCPExportStore {
	return NewMCPExportStore(DefaultExportTTL, DefaultExportMaxEntries)
}

func NewMCPExportStore(ttl time.Duration, max int) *MCPExportStore {
	if ttl <= 0 {
		ttl = DefaultExportTTL
	}
	if max <= 0 {
		max = DefaultExportMaxEntries
	}
	return &MCPExportStore{ttl: ttl, max: max, items: map[string]*storedMCPExport{}}
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (s *MCPExportStore) pruneLocked(now time.Time) {
	for id, item := range s.items {
		if !item.meta.ExpiresAt.After(now) {
			wipeBytes(item.config)
			wipeBytes(item.qr)
			delete(s.items, id)
		}
	}
}

func (s *MCPExportStore) Put(a *MCPExportArtifact, now time.Time) (MCPExportMeta, error) {
	if a == nil || a.ID == "" || a.ActorID == "" || a.ProfileID == "" || a.Filename == "" || len(a.Config) == 0 {
		return MCPExportMeta{}, errMCPExportInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	// Evict oldest if over capacity.
	for len(s.items) >= s.max {
		var oldestID string
		var oldest time.Time
		for id, item := range s.items {
			if oldestID == "" || item.meta.CreatedAt.Before(oldest) {
				oldestID, oldest = id, item.meta.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		wipeBytes(s.items[oldestID].config)
		wipeBytes(s.items[oldestID].qr)
		delete(s.items, oldestID)
	}
	cfg := append([]byte(nil), a.Config...)
	qr := append([]byte(nil), a.QRPNG...)
	sum := sha256.Sum256(cfg)
	meta := MCPExportMeta{
		ID: a.ID, ProfileID: a.ProfileID, Filename: a.Filename, ContentType: a.ContentType, Format: a.Format,
		Size: len(cfg), SHA256: hex.EncodeToString(sum[:]), QRAvailable: len(qr) > 0,
		CreatedAt: now, ExpiresAt: now.Add(s.ttl),
	}
	s.items[a.ID] = &storedMCPExport{meta: meta, actor: a.ActorID, config: cfg, qr: qr}
	return meta, nil
}

func (s *MCPExportStore) List(actorID string, now time.Time) []MCPExportMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	out := []MCPExportMeta{}
	for _, item := range s.items {
		if item.actor == actorID {
			out = append(out, item.meta)
		}
	}
	return out
}

func (s *MCPExportStore) GetMeta(actorID, id string, now time.Time) (MCPExportMeta, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	item, ok := s.items[id]
	if !ok || item.actor != actorID {
		return MCPExportMeta{}, false
	}
	return item.meta, true
}

// GetForDelivery возвращает копии байтов без потребления артефакта (доставка
// в Telegram не должна лишать пользователя возможности выгрузить файл в ЛК).
func (s *MCPExportStore) GetForDelivery(actorID, id string, now time.Time) (MCPExportArtifact, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	item, ok := s.items[id]
	if !ok || item.actor != actorID {
		return MCPExportArtifact{}, false
	}
	return MCPExportArtifact{
		ID: item.meta.ID, ActorID: item.actor, ProfileID: item.meta.ProfileID, Filename: item.meta.Filename,
		ContentType: item.meta.ContentType, Format: item.meta.Format,
		Config: append([]byte(nil), item.config...), QRPNG: append([]byte(nil), item.qr...),
		QRAvailable: item.meta.QRAvailable, Size: item.meta.Size, SHA256: item.meta.SHA256,
		CreatedAt: item.meta.CreatedAt, ExpiresAt: item.meta.ExpiresAt,
	}, true
}

// Consume одноразово выдаёт артефакт и затирает его байты.
func (s *MCPExportStore) Consume(actorID, id string, now time.Time) (MCPExportArtifact, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	item, ok := s.items[id]
	if !ok || item.actor != actorID {
		return MCPExportArtifact{}, false
	}
	out := MCPExportArtifact{
		ID: item.meta.ID, ActorID: item.actor, ProfileID: item.meta.ProfileID, Filename: item.meta.Filename,
		ContentType: item.meta.ContentType, Format: item.meta.Format,
		Config: append([]byte(nil), item.config...), QRPNG: append([]byte(nil), item.qr...),
		QRAvailable: item.meta.QRAvailable, Size: item.meta.Size, SHA256: item.meta.SHA256,
		CreatedAt: item.meta.CreatedAt, ExpiresAt: item.meta.ExpiresAt,
	}
	wipeBytes(item.config)
	wipeBytes(item.qr)
	delete(s.items, id)
	return out, true
}

func (s *MCPExportStore) Discard(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item, ok := s.items[id]; ok {
		wipeBytes(item.config)
		wipeBytes(item.qr)
		delete(s.items, id)
	}
}
