package mcpserver_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// An agent sees a page's screenshot as an image, through the page, and only
// where its person can read the page (docs/adr/0015).
func TestAnAgentSeesAPagesImage(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	call(t, dana, "whoami", nil)
	sam := h.connect(t, "sub-sam", "sam@acme.test")
	call(t, sam, "whoami", nil)
	owner := actorFor(t, h, "dana@acme.test")

	doc := createWith(t, h, owner, "engineering", "Onboarding",
		"The error:\n\n![The login error](onboarding.files/error.png)\n\nThe [contract](onboarding.files/contract.pdf).\n")
	img := image.NewRGBA(image.Rect(0, 0, 3200, 1600))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(10, 10, color.RGBA{255, 0, 0, 255})
	var shot bytes.Buffer
	if err := png.Encode(&shot, img); err != nil {
		t.Fatal(err)
	}
	if _, err := h.files.Upload(context.Background(), owner, doc.ID.String(), "error.png", bytes.NewReader(shot.Bytes())); err != nil {
		t.Fatal(err)
	}
	if _, err := h.files.Upload(context.Background(), owner, doc.ID.String(), "contract.pdf", strings.NewReader("%PDF-1.4\n%%EOF\n")); err != nil {
		t.Fatal(err)
	}

	// The page says what it holds.
	header, isErr := call(t, dana, "get_document", map[string]any{"document": "wiki:engineering/onboarding"})
	if isErr || !strings.Contains(header, "files: onboarding.files/contract.pdf (application/pdf, ") ||
		!strings.Contains(header, "onboarding.files/error.png (image/png, ") {
		t.Errorf("get_document header:\n%s", header)
	}

	// By the link as written, scaled to what a model sees.
	res := callRaw(t, dana, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "onboarding.files/error.png"})
	if res.IsError || len(res.Content) != 2 {
		t.Fatalf("get_file: %+v", res)
	}
	desc := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(desc, "error.png in wiki:engineering/onboarding") || !strings.Contains(desc, "3200×1600, scaled to 1568×784") {
		t.Errorf("description %q", desc)
	}
	picture, ok := res.Content[1].(*mcp.ImageContent)
	if !ok || picture.MIMEType != "image/png" {
		t.Fatalf("not an image: %+v", res.Content[1])
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(picture.Data))
	if err != nil || cfg.Width != 1568 || cfg.Height != 784 {
		t.Errorf("the image sent is %+v, %v", cfg, err)
	}

	// By name, the same. A PDF is described, not sent.
	if res := callRaw(t, dana, "get_file", map[string]any{"document": doc.ID.String(), "file": "error.png"}); res.IsError {
		t.Errorf("by name: %+v", res.Content)
	}
	text, isErr := call(t, dana, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "contract.pdf"})
	if isErr || !strings.Contains(text, "is a PDF") {
		t.Errorf("a PDF: %q", text)
	}

	// Someone who cannot read the page learns nothing of it or its files.
	text, isErr = call(t, sam, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "error.png"})
	if !isErr || strings.Contains(text, "image/png") {
		t.Errorf("a stranger: %q (error %v)", text, isErr)
	}
	if _, err := h.sharing.Share(context.Background(), owner, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: "sam@acme.test", Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}
	if res := callRaw(t, sam, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "error.png"}); res.IsError {
		t.Errorf("after sharing: %+v", res.Content)
	}

	// A file the page does not hold, and a link to nowhere, are told apart
	// from a misuse.
	if text, isErr := call(t, dana, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "nothing.png"}); !isErr || !strings.Contains(text, "get_document lists") {
		t.Errorf("a missing file: %q", text)
	}
	if text, isErr := call(t, dana, "get_file", map[string]any{"document": "wiki:engineering/onboarding", "file": "https://example.com/x.png"}); !isErr || !strings.Contains(text, "link as the page writes it") {
		t.Errorf("a URL: %q", text)
	}
}

func callRaw(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}
