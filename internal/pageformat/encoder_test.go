package pageformat

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// skipWithoutEncoder skips tests that run avifenc on machines without it.
func skipWithoutEncoder(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath(encoderName)
	if err != nil {
		t.Skip("avifenc not installed")
	}
	return p
}

func TestResolveEncoder_FallsBackWhenPathIsMinimal(t *testing.T) {
	real := skipWithoutEncoder(t)
	t.Setenv("PATH", "")
	got, err := resolveEncoder([]string{filepath.Join(t.TempDir(), "absent"), real})
	if err != nil {
		t.Fatalf("resolveEncoder: %v", err)
	}
	if got != real {
		t.Fatalf("got %q, want %q", got, real)
	}
}

func TestResolveEncoder_MissingGivesInstallHint(t *testing.T) {
	t.Setenv("PATH", "")
	_, err := resolveEncoder([]string{filepath.Join(t.TempDir(), "absent")})
	if !errors.Is(err, ErrEncoderMissing) {
		t.Fatalf("err = %v, want ErrEncoderMissing", err)
	}
	if !strings.Contains(err.Error(), "brew install libavif") {
		t.Fatalf("error %q lacks the install hint", err)
	}
}

func TestCheckEncoder_FindsInstalledEncoder(t *testing.T) {
	skipWithoutEncoder(t)
	if err := CheckEncoder(); err != nil {
		t.Fatalf("CheckEncoder: %v", err)
	}
}
