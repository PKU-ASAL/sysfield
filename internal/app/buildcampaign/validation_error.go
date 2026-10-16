package buildcampaign

// Invalid reports a specific input error without exposing diagnostic context.
func Invalid(message string) error { return validationError{message} }

type validationError struct{ message string }

func (e validationError) Error() string       { return e.message }
func (e validationError) UserMessage() string { return e.message }
func (e validationError) Unwrap() error       { return ErrInvalidCampaign }
