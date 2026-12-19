package transaction

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type approvalFunc func(context.Context, ApprovalRequest) (bool, error)

func (f approvalFunc) Approve(ctx context.Context, req ApprovalRequest) (bool, error) {
	return f(ctx, req)
}

func TestWithApproval(t *testing.T) {
	start := time.Unix(100, 0)
	plan := Plan{ID: "example", Before: "before", After: "after", Deadline: start.Add(time.Hour), State: Prepared}
	for _, tc := range []struct {
		name                                                   string
		available, allow, expires, cancelled, initiallyExpired bool
		want                                                   error
	}{
		{name: "approved", available: true, allow: true},
		{name: "missing provider", want: ErrApprovalUnavailable},
		{name: "denied", available: true, want: ErrApprovalDenied},
		{name: "expired before approval", available: true, allow: true, initiallyExpired: true, want: ErrSessionExpired},
		{name: "expires during approval", available: true, allow: true, expires: true, want: ErrSessionExpired},
		{name: "cancelled during approval", available: true, allow: true, cancelled: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			at := start
			session := OperatorSession{ID: "session", Operator: "operator", ExpiresAt: start.Add(time.Minute)}
			if tc.initiallyExpired {
				at = session.ExpiresAt
			}
			var provider ApprovalProvider
			if tc.available {
				provider = approvalFunc(func(_ context.Context, req ApprovalRequest) (bool, error) {
					if tc.initiallyExpired || req.Plan != plan || req.SessionID != session.ID || req.Operator != session.Operator || req.Action != "change" || req.Target != "example-target" {
						t.Fatalf("unexpected approval request: %+v", req)
					}
					if tc.expires {
						at = session.ExpiresAt
					}
					if tc.cancelled {
						cancel()
					}
					return tc.allow, nil
				})
			}
			called := 0
			err := WithApproval(ctx, func() time.Time { return at }, session, provider, "change", "example-target", plan, func(_ context.Context, got Plan) error {
				called++
				if got != plan {
					t.Fatalf("executed wrong plan: %+v", got)
				}
				return nil
			})
			if !errors.Is(err, tc.want) || (tc.want == nil && called != 1) || (tc.want != nil && called != 0) {
				t.Fatalf("error %v, calls %d; wanted %v", err, called, tc.want)
			}
		})
	}
}

func TestHTTPSApprovalDevice(t *testing.T) {
	key, secret, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/deny":
			w.WriteHeader(http.StatusNoContent)
			return
		case "/redirect":
			http.Redirect(w, r, "/approve", http.StatusTemporaryRedirect)
			return
		case "/oversized":
			_, _ = w.Write(make([]byte, ed25519.SignatureSize+1))
			return
		}
		var challenge DeviceApprovalChallenge
		if err := json.NewDecoder(r.Body).Decode(&challenge); err != nil {
			http.Error(w, "bad fixture request", http.StatusBadRequest)
			return
		}
		payload, err := challenge.SigningBytes()
		if err != nil {
			http.Error(w, "bad fixture challenge", http.StatusBadRequest)
			return
		}
		_, _ = w.Write(ed25519.Sign(secret, payload))
	}))
	defer server.Close()
	request := ApprovalRequest{Operator: "operator-a", Plan: Plan{Deadline: time.Now().Add(time.Minute)}}
	for _, tc := range []struct {
		path string
		want bool
		fail bool
	}{
		{"/approve", true, false},
		{"/deny", false, false},
		{"/redirect", false, true},
		{"/oversized", false, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			device, err := NewHTTPSApprovalDevice(server.URL+tc.path, server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			provider, err := NewSignedDeviceApproval(request.Operator, key, device)
			if err != nil {
				t.Fatal(err)
			}
			approved, err := provider.Approve(context.Background(), request)
			if approved != tc.want || (err != nil) != tc.fail {
				t.Fatalf("approved = %v, error = %v", approved, err)
			}
		})
	}
}

func TestProtectedOperationThroughHTTPSDeviceHandler(t *testing.T) {
	key, secret, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	session := OperatorSession{ID: "example-session", Operator: "example-operator", ExpiresAt: time.Now().Add(time.Minute)}
	plan := Plan{ID: "example", Before: "before", After: "after", Deadline: session.ExpiresAt, State: Prepared}
	for _, tc := range []struct {
		name          string
		trusted, sign bool
		want          error
	}{
		{"approved", true, true, nil},
		{"operator refused", true, false, ErrApprovalDenied},
		{"untrusted caller", false, false, ErrApprovalUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompts := make(chan ApprovalRequest, 1)
			decision := "deny\n"
			if tc.sign {
				decision = "approve\n"
			}
			terminal := &terminalFixture{input: strings.NewReader(decision)}
			prompt, err := NewTerminalApprovalPrompt(func(context.Context) (io.ReadWriteCloser, error) {
				return terminal, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			device, err := NewPromptApprovalDevice(secret, func(ctx context.Context, request ApprovalRequest) (bool, error) {
				approved, err := prompt(ctx, request)
				prompts <- request
				return approved, err
			})
			if err != nil {
				t.Fatal(err)
			}
			handler, err := NewDeviceApprovalHandler(func(*http.Request) bool { return tc.trusted }, device)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewTLSServer(handler)
			defer server.Close()
			transport, err := NewHTTPSApprovalDevice(server.URL, server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			provider, err := NewSignedDeviceApproval(session.Operator, key, transport)
			if err != nil {
				t.Fatal(err)
			}
			ran := false
			err = WithApproval(context.Background(), time.Now, session, provider, "reserve", "example-device", plan,
				func(_ context.Context, got Plan) error {
					ran = got.ID == plan.ID
					return nil
				})
			if !errors.Is(err, tc.want) || ran != tc.sign {
				t.Fatalf("operation ran = %v, error = %v; want %v", ran, err, tc.want)
			}
			select {
			case got := <-prompts:
				if output := terminal.output.String(); !strings.Contains(output, plan.Before) || !strings.Contains(output, plan.After) {
					t.Fatalf("terminal did not show plan: %q", output)
				}
				if !tc.trusted || got.SessionID != session.ID || got.Operator != session.Operator ||
					got.Action != "reserve" || got.Target != "example-device" || got.Plan.ID != plan.ID {
					t.Fatalf("unexpected prompt: %+v", got)
				}
			default:
				if tc.trusted {
					t.Fatal("trusted request did not reach device")
				}
			}
		})
	}
}

func TestPromptApprovalDeviceDoesNotSignAfterCancellation(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	device, err := NewPromptApprovalDevice(key, func(context.Context, ApprovalRequest) (bool, error) {
		cancel()
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	signature, err := device.RequestSignature(ctx, DeviceApprovalChallenge{})
	if !errors.Is(err, context.Canceled) || len(signature) != 0 {
		t.Fatalf("signature length = %d, error = %v", len(signature), err)
	}
}

type terminalFixture struct {
	input  *strings.Reader
	output strings.Builder
}

func (t *terminalFixture) Read(p []byte) (int, error)  { return t.input.Read(p) }
func (t *terminalFixture) Write(p []byte) (int, error) { return t.output.Write(p) }
func (t *terminalFixture) Close() error                { return nil }

func TestTerminalApprovalPrompt(t *testing.T) {
	for _, input := range []string{"approve\n", "deny\n", "approve later\n", "approve"} {
		t.Run(input, func(t *testing.T) {
			terminal := &terminalFixture{input: strings.NewReader(input)}
			prompt, err := NewTerminalApprovalPrompt(func(context.Context) (io.ReadWriteCloser, error) {
				return terminal, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			req := ApprovalRequest{Action: "reserve", Target: "example\x1b\u202e-device",
				Plan: Plan{Before: "previous", After: "proposed"}}
			approved, err := prompt(context.Background(), req)
			if approved != (input == "approve\n") || (err != nil) != (input == "approve") {
				t.Fatalf("approved = %v, error = %v", approved, err)
			}
			output := terminal.output.String()
			for _, want := range []string{"reserve", "previous", "proposed", "\\u001b", "\\u{202E}"} {
				if !strings.Contains(output, want) {
					t.Fatalf("missing %q in display: %q", want, output)
				}
			}
			if strings.ContainsAny(output, "\x1b\u202e") {
				t.Fatalf("active control in output: %q", output)
			}
		})
	}
}
