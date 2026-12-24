package aopexec

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/aop/types"
)

func TestContinuationFromResultReadsTheStructuredField(t *testing.T) {
	cases := []struct {
		name    string
		result  *types.CommandResult
		want    string
		wantErr bool
	}{
		{
			name:   "rotated id",
			result: &types.CommandResult{SessionId: "abc123"},
			want:   "abc123",
		},
		{
			name:   "rotation suffix is part of the id",
			result: &types.CommandResult{SessionId: "resume-cmd-session-2"},
			want:   "resume-cmd-session-2",
		},
		{
			name:   "surrounding whitespace",
			result: &types.CommandResult{SessionId: " abc123 "},
			want:   "abc123",
		},
		{
			name:    "empty field",
			result:  &types.CommandResult{},
			wantErr: true,
		},
		{
			name:    "whitespace field",
			result:  &types.CommandResult{SessionId: "  "},
			wantErr: true,
		},
		{
			name:    "nil result",
			result:  nil,
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := continuationFromResult(tc.result)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("continuationFromResult(%+v) = %q, want an error", tc.result, got)
				}
				if !strings.Contains(err.Error(), "CommandResult.session_id") {
					t.Fatalf("error = %v, want it to name the missing field", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("continuationFromResult(%+v): %v", tc.result, err)
			}
			if got != tc.want {
				t.Fatalf("continuationFromResult(%+v) = %q, want %q", tc.result, got, tc.want)
			}
		})
	}
}
