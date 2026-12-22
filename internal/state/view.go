package state

import "context"

// Overlay opens the state again, with the same identity, as a store whose writes stay in
// memory: a plan can be made on it that leaves the state, and this store, as they are.
func (s *Store) Overlay(ctx context.Context) (*Store, error) {
	s.mu.Lock()
	id, trusted := s.id, s.trusted
	s.mu.Unlock()
	o, err := openBackend(ctx, OverlayBackend(s.b, "plans"), Options{Identity: id})
	if err != nil {
		return nil, err
	}
	o.TrustReaders(trusted)
	return o, nil
}
