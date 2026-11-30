package nextdns

import (
	"errors"
	"fmt"
	"testing"

	sdknextdns "github.com/jacaudi/nextdns"
)

func TestIsNotFoundError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "regular error",
			err:      errors.New("some error"),
			expected: false,
		},
		{
			name:     "wrapped regular error",
			err:      WrapError("operation failed", errors.New("some error")),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNotFoundError(tt.err); got != tt.expected {
				t.Errorf("IsNotFoundError() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestIsAuthError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "regular error",
			err:      errors.New("unauthorized"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsAuthError(tt.err); got != tt.expected {
				t.Errorf("IsAuthError() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestIsDuplicateError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "regular error",
			err:      errors.New("duplicate"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDuplicateError(tt.err); got != tt.expected {
				t.Errorf("IsDuplicateError() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestWrapError(t *testing.T) {
	origErr := errors.New("original error")
	wrapped := WrapError("operation failed", origErr)

	if wrapped == nil {
		t.Fatal("WrapError returned nil")
	}

	if !errors.Is(wrapped, origErr) {
		t.Error("wrapped error should contain original error")
	}

	expected := "operation failed: original error"
	if wrapped.Error() != expected {
		t.Errorf("wrapped.Error() = %q, want %q", wrapped.Error(), expected)
	}
}

func TestWrapErrorNil(t *testing.T) {
	wrapped := WrapError("operation failed", nil)
	if wrapped != nil {
		t.Errorf("WrapError(nil) should return nil, got %v", wrapped)
	}
}

func TestHasErrorCode(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		code     string
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			code:     "not_found",
			expected: false,
		},
		{
			name:     "regular error",
			err:      errors.New("some error"),
			code:     "not_found",
			expected: false,
		},
		{
			name:     "wrapped regular error",
			err:      WrapError("operation failed", errors.New("some error")),
			code:     "duplicate",
			expected: false,
		},
		{
			name:     "empty code",
			err:      errors.New("some error"),
			code:     "",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasErrorCode(tt.err, tt.code); got != tt.expected {
				t.Errorf("HasErrorCode() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestSDKSentinels(t *testing.T) {
	tests := []struct {
		name string
		fn   func(error) bool
		err  error
		want bool
	}{
		{"not found sentinel", IsNotFoundError, fmt.Errorf("get profile: %w", sdknextdns.ErrNotFound), true},
		{"not found vs unauthorized", IsNotFoundError, sdknextdns.ErrUnauthorized, false},
		{"unauthorized sentinel", IsAuthError, fmt.Errorf("get profile: %w", sdknextdns.ErrUnauthorized), true},
		{"unauthorized vs not found", IsAuthError, sdknextdns.ErrNotFound, false},
		{"duplicate sentinel", IsDuplicateError, fmt.Errorf("add: %w", sdknextdns.ErrDuplicate), true},
		{"duplicate vs not found", IsDuplicateError, sdknextdns.ErrNotFound, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(tt.err); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
