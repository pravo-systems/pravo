package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/pravo-systems/pravo/internal/config"
)

// A provider of a read run is never asked to change an object.
func TestReadModeRefusesApplyResourceChange(t *testing.T) {
	null := tftypes.NewValue(tftypes.DynamicPseudoType, nil)
	root := &config.Root{Mode: config.ModeRead}
	g := NewProviders(root, nil).guard(nil, "aws").(*writeOnlyGuard)
	if _, _, err := g.ApplyResourceChange(context.Background(), "aws_s3_bucket", null, null, null, nil); !errors.Is(err, ErrReadMode) {
		t.Fatalf("err = %v, want ErrReadMode", err)
	}
	if g := NewProviders(&config.Root{}, nil).guard(nil, "aws").(*writeOnlyGuard); g.readOnly {
		t.Error("a root with no mode is read-only")
	}
}
