package jobmanifest_test

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// exampleMarker tags the one YAML block in docs/k8s-design.md that must equal S1.
const exampleMarker = "<!-- jobmanifest-example: S1 -->"

// exampleBlock returns the body of the yaml fence that directly follows the marker.
func exampleBlock(doc []byte) ([]byte, error) {
	marker := []byte(exampleMarker + "\n")
	switch bytes.Count(doc, marker) {
	case 0:
		return nil, errors.New("example marker not found")
	case 1:
	default:
		return nil, errors.New("example marker appears more than once")
	}
	_, rest, _ := bytes.Cut(doc, marker)
	rest, ok := bytes.CutPrefix(rest, []byte("```yaml\n"))
	if !ok {
		return nil, errors.New("example marker is not directly followed by a yaml fence")
	}
	if bytes.HasPrefix(rest, []byte("```\n")) {
		return nil, errors.New("example yaml block is empty")
	}
	body, _, ok := bytes.Cut(rest, []byte("\n```\n"))
	if !ok {
		return nil, errors.New("example yaml block is not closed")
	}
	return append(body, '\n'), nil
}

const exampleFence = "```yaml\nkind: Job\n```\n"

func TestExampleBlockExtractsMarkedYAML(t *testing.T) {
	body, err := exampleBlock([]byte("前文\n\n" + exampleMarker + "\n" + exampleFence + "\n后文\n"))
	if err != nil || string(body) != "kind: Job\n" {
		t.Fatalf("exampleBlock() = %q, %v", body, err)
	}
}

func TestExampleBlockRejectsMissingOrAmbiguousBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, doc string
	}{
		{"no marker", "# 设计\n\n" + exampleFence},
		{"marker without yaml", exampleMarker + "\n\n" + exampleFence},
		{"other language", exampleMarker + "\n```text\nkind: Job\n```\n"},
		{"duplicate marker", exampleMarker + "\n" + exampleFence + exampleMarker + "\n" + exampleFence},
		{"unclosed fence", exampleMarker + "\n```yaml\nkind: Job\n"},
		{"empty block", exampleMarker + "\n```yaml\n```\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if body, err := exampleBlock([]byte(tc.doc)); err == nil {
				t.Fatalf("got block %q, want error", body)
			}
		})
	}
}

// TestDesignDocEmbedsStandaloneGolden is acceptance example 5: only trailing newlines are ignored.
func TestDesignDocEmbedsStandaloneGolden(t *testing.T) {
	doc, err := os.ReadFile("../../docs/k8s-design.md")
	if err != nil {
		t.Fatal(err)
	}
	block, err := exampleBlock(doc)
	if err != nil {
		t.Fatalf("docs/k8s-design.md: %v", err)
	}
	got := bytes.TrimRight(block, "\n")
	want := bytes.TrimRight(readGolden(t, "testdata/S1.yaml"), "\n")
	if !bytes.Equal(got, want) {
		t.Errorf("docs/k8s-design.md example differs from testdata/S1.yaml:\n%s", block)
	}
}
