package pravo

import (
	"fmt"
	"testing"

	"github.com/pravo-systems/pravo/internal/state"
)

func TestCodeOfCredentials(t *testing.T) {
	err := fmt.Errorf("prod: %w", fmt.Errorf("%w: wrong account", state.ErrCredentials))
	if got := CodeOf(err); got != ExitCredentials || int(got) != 8 {
		t.Errorf("code %d", got)
	}
}
