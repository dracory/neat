package query

import (
	"github.com/dracory/neat/database/validation"
	neaterrors "github.com/dracory/neat/errors"
)

// Validate validates the model configured with Model using validate struct tags.
func (q *Query) Validate(groups ...string) error {
	if q == nil || q.model == nil || !q.modelExplicit {
		return neaterrors.ErrNilModel
	}
	return validation.Validate(q.model, groups...)
}
