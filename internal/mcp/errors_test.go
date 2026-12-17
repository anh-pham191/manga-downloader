package mcp

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
)

func TestMapError_CFExpired(t *testing.T) {
	te := MapError(fetcher.ErrCloudflareExpired)
	if te.Code != CodeCFTokenExpired {
		t.Fatalf("code = %q, want %q", te.Code, CodeCFTokenExpired)
	}
	if te.Message == "" {
		t.Fatal("message must guide the caller to update_cookie")
	}
}

func TestMapError_Generic(t *testing.T) {
	te := MapError(errors.New("boom"))
	if te.Code != CodeInternal {
		t.Fatalf("code = %q, want INTERNAL", te.Code)
	}
}

func TestMapError_Nil(t *testing.T) {
	if MapError(nil) != nil {
		t.Fatal("MapError(nil) must return nil")
	}
}

func TestMapError_EncoderMissing(t *testing.T) {
	te := MapError(fmt.Errorf("check encoder: %w", pageformat.ErrEncoderMissing))
	if te.Code != CodeEncoderMissing {
		t.Fatalf("code = %q, want %q", te.Code, CodeEncoderMissing)
	}
	if !strings.Contains(te.Message, "brew install libavif") {
		t.Fatalf("message %q must give the install command", te.Message)
	}
}
