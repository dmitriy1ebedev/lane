package releases

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dmitriy1ebedev/lane/transaction"
)

const (
	stateName        = "release-state.json"
	maxArtifactBytes = 16 << 20
	maxStateBytes    = 46 << 20
)

// IsolatedStore activates artifacts inside an explicitly supplied directory.
// Use one owner per directory; readers can reopen after that owner closes.
// The store never launches an artifact or changes system services.
type IsolatedStore struct {
	mu   sync.Mutex
	root *os.Root
}

type storedRelease struct {
	Metadata Metadata
	Artifact []byte
}

type releaseState struct {
	Active   storedRelease
	Previous *storedRelease
	Ticket   transaction.RollbackTicket
}

// OpenIsolatedStore opens an existing, dedicated directory.
func OpenIsolatedStore(path string) (*IsolatedStore, error) {
	if path == "" {
		return nil, errors.New("release directory required")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &IsolatedStore{root: root}, nil
}

func (s *IsolatedStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.root.Close()
}

// Seed imports a verified baseline into an empty store.
func (s *IsolatedStore) Seed(ctx context.Context, baseline Metadata, artifact []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.root.Lstat(stateName); err == nil {
		return errors.New("release store already initialized")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	state := releaseState{Active: storedRelease{Metadata: baseline, Artifact: artifact}}
	if err := state.Active.validate(); err != nil {
		return err
	}
	return s.save(ctx, state)
}

// Install assesses independent candidate evidence and binds rollback to the
// actual active artifact before atomically replacing the store state.
func (s *IsolatedStore) Install(ctx context.Context, candidate Metadata, artifact []byte,
	observed Observed, ticket transaction.RollbackTicket, now time.Time,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.load()
	if err != nil {
		return err
	}
	next := storedRelease{Metadata: candidate, Artifact: artifact}
	if err := next.validate(); err != nil {
		return err
	}
	assessment, err := Assess(candidate, observed, ticket, now)
	if err != nil {
		return err
	}
	if !assessment.Ready() {
		return errors.New("release assessment did not authorize installation")
	}
	active := current.Active.Metadata
	if candidate.ID == active.ID || candidate.TransactionID == active.TransactionID ||
		candidate.Previous != active.ID || !strings.EqualFold(candidate.RollbackDigest, active.Digest) {
		return errors.New("release rollback baseline does not match active artifact")
	}
	return s.save(ctx, releaseState{Active: next, Previous: &current.Active, Ticket: ticket})
}

// Rollback restores the retained baseline for exactly the named active
// transaction. A successful rollback consumes the stored rollback ticket.
func (s *IsolatedStore) Rollback(ctx context.Context, transactionID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.load()
	if err != nil {
		return err
	}
	if state.Previous == nil || state.Ticket.TxID != transactionID || now.IsZero() {
		return errors.New("no rollback for the requested transaction")
	}
	if err := state.Ticket.CanApply(now); err != nil {
		return err
	}
	return s.save(ctx, releaseState{Active: *state.Previous})
}

// Active reads and verifies the active artifact from storage.
func (s *IsolatedStore) Active() (Metadata, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.load()
	if err != nil {
		return Metadata{}, nil, err
	}
	return state.Active.Metadata, state.Active.Artifact, nil
}

func (r storedRelease) validate() error {
	if err := r.Metadata.Validate(); err != nil {
		return err
	}
	if len(r.Artifact) == 0 || len(r.Artifact) > maxArtifactBytes {
		return errors.New("release artifact outside supported size")
	}
	digest := sha256.Sum256(r.Artifact)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), r.Metadata.Digest) {
		return errors.New("stored release artifact digest mismatch")
	}
	return nil
}

func (s *IsolatedStore) load() (releaseState, error) {
	var state releaseState
	info, err := s.root.Lstat(stateName)
	if err != nil {
		return state, err
	}
	if !info.Mode().IsRegular() {
		return state, errors.New("release state must be a regular file")
	}
	file, err := s.root.Open(stateName)
	if err != nil {
		return state, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStateBytes+1))
	if err != nil {
		return state, err
	}
	if len(data) > maxStateBytes {
		return state, errors.New("release state exceeds size limit")
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if err := state.Active.validate(); err != nil {
		return state, err
	}
	if state.Previous != nil {
		if err := state.Previous.validate(); err != nil {
			return state, err
		}
		active, prior := state.Active.Metadata, state.Previous.Metadata
		if active.Previous != prior.ID || state.Ticket.TxID != active.TransactionID ||
			!strings.EqualFold(state.Ticket.SnapshotDigest, active.RollbackDigest) ||
			!strings.EqualFold(active.RollbackDigest, prior.Digest) {
			return state, errors.New("stored release rollback binding mismatch")
		}
	}
	return state, nil
}

func (s *IsolatedStore) save(ctx context.Context, state releaseState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > maxStateBytes {
		return errors.New("release state exceeds size limit")
	}
	temp := ".release-" + rand.Text()
	file, err := s.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.root.Remove(temp)
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.root.Rename(temp, stateName)
}
