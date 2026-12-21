package module

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestConflictErrorIsErrConflict(t *testing.T) {
	by := int64(4)
	err := fmt.Errorf("save: %w", ConflictError{UpdatedBy: &by, UpdatedAt: time.Unix(5, 0)})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("errors.Is(%v, ErrConflict) = false", err)
	}
	var ce ConflictError
	if !errors.As(err, &ce) || ce.UpdatedBy == nil || *ce.UpdatedBy != 4 {
		t.Errorf("errors.As = %+v", ce)
	}
	if errors.Is(errors.New("other"), ErrConflict) {
		t.Error("unrelated error is ErrConflict")
	}
}
