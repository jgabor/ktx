package experiment

import (
	"errors"
	"fmt"
)

// ErrExperimentExists reports an experiment ID that is already in use.
var ErrExperimentExists = errors.New("experiment id already exists")

// InputError marks a comparison the caller has to change: a missing, malformed
// or conflicting option. Unknown registered IDs are benchregistry.UnknownIDError.
// Any other error is a failing dependency or environment.
type InputError struct{ Err error }

func (e *InputError) Error() string { return e.Err.Error() }
func (e *InputError) Unwrap() error { return e.Err }

func inputErrorf(format string, args ...any) error {
	return &InputError{Err: fmt.Errorf(format, args...)}
}

// asInputError marks a non-nil err as an InputError.
func asInputError(err error) error {
	if err == nil {
		return nil
	}
	return &InputError{Err: err}
}

// preflightInputReasons are the preflight reasons a caller fixes by changing an
// option or a file it names. The others describe the image, checkout or host.
var preflightInputReasons = map[string]bool{
	"runtime_config_invalid":          true,
	"project_runtime_config_conflict": true,
	"pipeline_config_invalid":         true,
	"pricing_snapshot_mismatch":       true,
}
