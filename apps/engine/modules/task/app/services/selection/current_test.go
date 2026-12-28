package selection

import "testing"

func TestCurrentIsTheReadOfAnOpenRuntime(t *testing.T) {
	type runtime struct {
		closed bool
		read   *Service
	}
	service := &Service{}
	state := func(r *runtime) (bool, *Service) { return r.closed, r.read }
	for name, c := range map[string]struct {
		runtime *runtime
		want    *Service
	}{
		"open": {&runtime{read: service}, service}, "closed": {&runtime{closed: true, read: service}, nil},
		"without a read": {&runtime{}, nil}, "absent": {nil, nil},
	} {
		if got := Current(c.runtime, state); got != c.want {
			t.Error(name, got)
		}
	}
}
