package observation

import "context"

type Repository interface {
	UpsertObservationSource(context.Context, Source) error
	GetObservationSource(context.Context, string) (Source, error)
	ListObservationSources(context.Context, string) ([]Source, error)
}

type Service struct{ Store Repository }

func (s *Service) Register(ctx context.Context, source Source) (Source, error) {
	if s == nil || s.Store == nil {
		return Source{}, ErrInvalidSource
	}
	if err := source.Validate(); err != nil {
		return Source{}, err
	}
	if err := s.Store.UpsertObservationSource(ctx, source); err != nil {
		return Source{}, err
	}
	return source, nil
}
