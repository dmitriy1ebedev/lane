package transaction

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	ErrSessionExpired      = errors.New("operator session missing or expired")
	ErrApprovalUnavailable = errors.New("approval provider unavailable")
	ErrApprovalDenied      = errors.New("operation approval denied")
)

// OperatorSession must come from the embedding application's authenticated
// session store. Request fields supplied by clients are not session evidence.
type OperatorSession struct {
	ID        string
	Operator  string
	ExpiresAt time.Time
}

// ApprovalRequest describes the exact change the operator is asked to approve.
type ApprovalRequest struct {
	SessionID string
	Operator  string
	Action    string
	Target    string
	Plan      Plan
}

// ApprovalProvider makes a fresh decision for the supplied session and plan.
type ApprovalProvider interface {
	Approve(context.Context, ApprovalRequest) (bool, error)
}

// WithApproval gates one protected operation. The caller owns authentication,
// durable transaction execution and idempotency. Approval is not returned as a
// reusable grant. The clock is sampled again after the approval provider returns.
func WithApproval(ctx context.Context, now func() time.Time, session OperatorSession,
	provider ApprovalProvider, action, target string, plan Plan,
	execute func(context.Context, Plan) error,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if now == nil || action == "" || target == "" || execute == nil || plan.State != Prepared {
		return errors.New("incomplete protected operation")
	}
	if err := plan.Validate(); err != nil {
		return err
	}
	at := now()
	if session.ID == "" || session.Operator == "" || !at.Before(session.ExpiresAt) {
		return ErrSessionExpired
	}
	if !at.Before(plan.Deadline) {
		return errors.New("protected plan expired")
	}
	if provider == nil {
		return ErrApprovalUnavailable
	}
	approved, err := provider.Approve(ctx, ApprovalRequest{
		SessionID: session.ID, Operator: session.Operator, Action: action, Target: target, Plan: plan,
	})
	if err != nil {
		return errors.Join(ErrApprovalUnavailable, err)
	}
	if !approved {
		return ErrApprovalDenied
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	at = now()
	if !at.Before(session.ExpiresAt) {
		return ErrSessionExpired
	}
	if !at.Before(plan.Deadline) {
		return errors.New("protected plan expired")
	}
	return execute(ctx, plan)
}

// OperatorAuthenticator verifies credentials against the embedding application's
// identity system and returns the canonical operator identity.
type OperatorAuthenticator interface {
	AuthenticateOperator(context.Context, string, string) (string, error)
}

// OperatorSessions keeps short-lived, revocable sessions in this process.
// Only token digests are retained. The embedding application owns credential
// transport, authentication rate limits and authorization to use this store.
type OperatorSessions struct {
	mu       sync.Mutex
	sessions map[[32]byte]OperatorSession
	auth     OperatorAuthenticator
	now      func() time.Time
	ttl      time.Duration
	capacity int
}

func NewOperatorSessions(auth OperatorAuthenticator, now func() time.Time, ttl time.Duration, capacity int) (*OperatorSessions, error) {
	if auth == nil || now == nil || ttl <= 0 || capacity < 1 {
		return nil, errors.New("invalid operator session configuration")
	}
	return &OperatorSessions{sessions: make(map[[32]byte]OperatorSession), auth: auth, now: now, ttl: ttl, capacity: capacity}, nil
}

// Login authenticates first and returns a bearer credential only once.
func (s *OperatorSessions) Login(ctx context.Context, identity, credential string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	operator, err := s.auth.AuthenticateOperator(ctx, identity, credential)
	if err != nil || operator == "" {
		return "", errors.New("operator authentication failed")
	}
	var randomBytes [48]byte
	if _, err := rand.Read(randomBytes[:]); err != nil {
		return "", err
	}
	bearer := base64.RawURLEncoding.EncodeToString(randomBytes[:32])
	id := base64.RawURLEncoding.EncodeToString(randomBytes[32:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	at := s.now()
	for digest, session := range s.sessions {
		if !at.Before(session.ExpiresAt) {
			delete(s.sessions, digest)
		}
	}
	if len(s.sessions) >= s.capacity {
		return "", errors.New("operator session capacity reached")
	}
	s.sessions[sha256.Sum256([]byte(bearer))] = OperatorSession{ID: id, Operator: operator, ExpiresAt: at.Add(s.ttl)}
	return bearer, nil
}

func (s *OperatorSessions) session(bearer string) (OperatorSession, error) {
	if s == nil || len(bearer) != base64.RawURLEncoding.EncodedLen(32) {
		return OperatorSession{}, ErrSessionExpired
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sha256.Sum256([]byte(bearer))]
	if !ok || !s.now().Before(session.ExpiresAt) {
		return OperatorSession{}, ErrSessionExpired
	}
	return session, nil
}

func (s *OperatorSessions) Revoke(bearer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sha256.Sum256([]byte(bearer)))
}

// Execute resolves the bearer internally and rechecks revocation after approval,
// before invoking the operation. Revocation does not interrupt an admitted write.
func (s *OperatorSessions) Execute(ctx context.Context, bearer string, provider ApprovalProvider,
	action, target string, plan Plan, execute func(context.Context, Plan) error,
) error {
	if execute == nil {
		return errors.New("missing protected operation")
	}
	session, err := s.session(bearer)
	if err != nil {
		return err
	}
	return WithApproval(ctx, s.now, session, provider, action, target, plan, func(ctx context.Context, approved Plan) error {
		current, err := s.session(bearer)
		if err != nil || current != session {
			return ErrSessionExpired
		}
		return execute(ctx, approved)
	})
}

// DeviceApprovalChallenge carries the exact request and a fresh nonce. A
// trusted device must show the change and sign only after explicit approval.
type DeviceApprovalChallenge struct {
	Request ApprovalRequest
	Nonce   [32]byte
}

// SigningBytes is the canonical, domain-separated payload for the device.
func (c DeviceApprovalChallenge) SigningBytes() ([]byte, error) {
	return json.Marshal(struct {
		Domain    string
		Challenge DeviceApprovalChallenge
	}{"lane-device-approval-v1", c})
}

// ApprovalDevice transports one challenge to an enrolled device. A refusal
// returns an empty signature; private keys remain on the device.
type ApprovalDevice interface {
	RequestSignature(context.Context, DeviceApprovalChallenge) ([]byte, error)
}

// SignedDeviceApproval binds verification to one operator and enrolled key.
type SignedDeviceApproval struct {
	operator string
	key      ed25519.PublicKey
	device   ApprovalDevice
}

func NewSignedDeviceApproval(operator string, key ed25519.PublicKey, device ApprovalDevice) (*SignedDeviceApproval, error) {
	if operator == "" || len(key) != ed25519.PublicKeySize || device == nil {
		return nil, errors.New("invalid approval device enrollment")
	}
	return &SignedDeviceApproval{operator: operator, key: append(ed25519.PublicKey(nil), key...), device: device}, nil
}

func (p *SignedDeviceApproval) Approve(ctx context.Context, request ApprovalRequest) (bool, error) {
	if p == nil || p.device == nil {
		return false, ErrApprovalUnavailable
	}
	if request.Operator != p.operator {
		return false, nil
	}
	challenge := DeviceApprovalChallenge{Request: request}
	if _, err := rand.Read(challenge.Nonce[:]); err != nil {
		return false, err
	}
	payload, err := challenge.SigningBytes()
	if err != nil {
		return false, err
	}
	signature, err := p.device.RequestSignature(ctx, challenge)
	if err != nil {
		return false, err
	}
	return ed25519.Verify(p.key, payload, signature), nil
}

// HTTPSApprovalDevice sends a challenge to one explicitly configured device
// endpoint. The supplied transport must authenticate that endpoint and may
// authenticate Lane to the device (for example with mutually authenticated TLS).
type HTTPSApprovalDevice struct {
	endpoint string
	client   http.Client
}

func NewHTTPSApprovalDevice(endpoint string, transport http.RoundTripper) (*HTTPSApprovalDevice, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || transport == nil {
		return nil, errors.New("approval device requires an explicit HTTPS endpoint and trusted transport")
	}
	return &HTTPSApprovalDevice{
		endpoint: u.String(),
		client: http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// RequestSignature posts JSON and accepts a raw Ed25519 signature or a 204
// refusal. The caller's deadline governs how long the device can respond.
func (d *HTTPSApprovalDevice) RequestSignature(ctx context.Context, challenge DeviceApprovalChallenge) ([]byte, error) {
	if d == nil || d.endpoint == "" {
		return nil, ErrApprovalUnavailable
	}
	ctx, cancel := context.WithDeadline(ctx, challenge.Request.Plan.Deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(challenge)
	if err != nil {
		return nil, err
	}
	if len(payload) > 64<<10 {
		return nil, errors.New("approval challenge exceeds size limit")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("approval device request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
	default:
		return nil, errors.New("approval device returned unexpected status")
	}
	signature, err := io.ReadAll(io.LimitReader(resp.Body, ed25519.SignatureSize+1))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return nil, errors.New("approval device returned invalid signature length")
	}
	return signature, ctx.Err()
}

// NewDeviceApprovalHandler implements the receiving side of the HTTPS approval
// protocol. authenticate verifies the calling Lane instance; device owns the
// trusted prompt and key and must return an empty signature on refusal.
func NewDeviceApprovalHandler(authenticate func(*http.Request) bool, device ApprovalDevice) (http.Handler, error) {
	if authenticate == nil || device == nil {
		return nil, errors.New("approval handler requires caller authentication and a device")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.TLS == nil || !authenticate(r) {
			http.Error(w, "approval caller denied", http.StatusForbidden)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		var challenge DeviceApprovalChallenge
		if err := decoder.Decode(&challenge); err != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid approval challenge", http.StatusBadRequest)
			return
		}
		req := challenge.Request
		if req.Operator == "" || req.SessionID == "" || req.Action == "" || req.Target == "" ||
			challenge.Nonce == ([32]byte{}) || req.Plan.State != Prepared || req.Plan.Validate() != nil {
			http.Error(w, "invalid protected operation", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), req.Plan.Deadline)
		defer cancel()
		if ctx.Err() != nil {
			http.Error(w, "approval challenge expired", http.StatusRequestTimeout)
			return
		}
		signature, err := device.RequestSignature(ctx, challenge)
		switch {
		case ctx.Err() != nil:
			http.Error(w, "approval challenge expired", http.StatusRequestTimeout)
		case err != nil:
			http.Error(w, "approval unavailable", http.StatusServiceUnavailable)
		case len(signature) == 0:
			w.WriteHeader(http.StatusNoContent)
		case len(signature) != ed25519.SignatureSize:
			http.Error(w, "invalid device response", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(signature)
		}
	}), nil
}

// ApprovalPrompt presents the complete operation to a local operator and
// returns true only after an explicit affirmative action. Implementations
// must honor cancellation and render request fields as inert text.
type ApprovalPrompt func(context.Context, ApprovalRequest) (bool, error)

// NewPromptApprovalDevice binds a local trusted prompt to a device-held key.
// Use it behind NewDeviceApprovalHandler, which authenticates Lane and
// validates the challenge before it reaches the prompt.
func NewPromptApprovalDevice(key ed25519.PrivateKey, prompt ApprovalPrompt) (ApprovalDevice, error) {
	if len(key) != ed25519.PrivateKeySize || prompt == nil {
		return nil, errors.New("approval device requires a signing key and a local prompt")
	}
	return &promptApprovalDevice{key: append(ed25519.PrivateKey(nil), key...), prompt: prompt}, nil
}

type promptApprovalDevice struct {
	key    ed25519.PrivateKey
	prompt ApprovalPrompt
}

func (d *promptApprovalDevice) RequestSignature(ctx context.Context, challenge DeviceApprovalChallenge) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := challenge.SigningBytes()
	if err != nil {
		return nil, err
	}
	approved, err := d.prompt(ctx, challenge.Request)
	if err != nil || !approved {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ed25519.Sign(d.key, payload), nil
}

// NewTerminalApprovalPrompt presents one operation at a time on a trusted
// terminal. open must return a dedicated handle whose Close interrupts Read
// and Write; never supply a shared stdin handle. Only the exact line "approve"
// approves a request. No output is interpreted as terminal control data.
func NewTerminalApprovalPrompt(open func(context.Context) (io.ReadWriteCloser, error)) (ApprovalPrompt, error) {
	if open == nil {
		return nil, errors.New("approval terminal opener required")
	}
	active := make(chan struct{}, 1)
	return func(ctx context.Context, request ApprovalRequest) (bool, error) {
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		case <-ctx.Done():
			return false, ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		terminal, err := open(ctx)
		if err != nil {
			return false, err
		}
		var closeOnce sync.Once
		closeTerminal := func() { closeOnce.Do(func() { _ = terminal.Close() }) }
		defer closeTerminal()
		stop := context.AfterFunc(ctx, closeTerminal)
		defer stop()

		payload, err := json.MarshalIndent(request, "", "  ")
		if err != nil {
			return false, err
		}
		// Escape non-ASCII text too, including bidi controls in request fields.
		var display strings.Builder
		for _, r := range string(payload) {
			if r > 126 {
				fmt.Fprintf(&display, "\\u{%X}", r)
			} else {
				display.WriteRune(r)
			}
		}
		if _, err := fmt.Fprintf(terminal, "Lane protected operation:\n%s\nType approve to confirm: ", display.String()); err != nil {
			return false, err
		}
		line, err := bufio.NewReaderSize(terminal, 32).ReadSlice('\n')
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			return false, err
		}
		return string(line) == "approve\n" || string(line) == "approve\r\n", nil
	}, nil
}
