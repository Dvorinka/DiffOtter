package gitlab

import (
	"strings"
	"testing"
)

func TestVerifyToken(t *testing.T) {
	secret := []byte("s3cr3t-t0k3n")
	cases := []struct {
		name    string
		secret  []byte
		header  string
		wantErr error
	}{
		{"valid", secret, "s3cr3t-t0k3n", nil},
		{"valid with whitespace", secret, "  s3cr3t-t0k3n  ", nil},
		{"missing secret", nil, "s3cr3t-t0k3n", ErrMissingSecret},
		{"empty secret", []byte(""), "s3cr3t-t0k3n", ErrMissingSecret},
		{"missing header", secret, "", ErrMissingToken},
		{"blank header", secret, "   ", ErrMissingToken},
		{"wrong token", secret, "wrong-token", ErrInvalidToken},
		{"too long", secret, strings.Repeat("x", maxTokenLength+1), ErrInvalidToken},
		{"case sensitive", secret, "S3CR3T-T0K3N", ErrInvalidToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyToken(tc.secret, tc.header)
			if tc.wantErr == nil && err != nil {
				t.Fatalf("VerifyToken() = %v, want nil", err)
			}
			if tc.wantErr != nil && err == nil {
				t.Fatalf("VerifyToken() = nil, want %v", tc.wantErr)
			}
			if tc.wantErr != nil && err != nil && !strings.Contains(err.Error(), tc.wantErr.Error()) {
				t.Fatalf("VerifyToken() = %v, want error containing %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidToken(t *testing.T) {
	cases := []struct {
		value string
		max   int
		want  bool
	}{
		{"Merge Request Hook", 128, true},
		{"merge_request", 128, true},
		{"abc-123_def.ghi", 128, true},
		{"550e8400-e29b-41d4-a716-446655440000", 128, true},
		{"", 128, false},
		{strings.Repeat("x", 129), 128, false},
		{"bad@token", 128, false},
		{"bad/token", 128, false},
	}
	for _, tc := range cases {
		if got := validToken(tc.value, tc.max); got != tc.want {
			t.Errorf("validToken(%q, %d) = %v, want %v", tc.value, tc.max, got, tc.want)
		}
	}
}
