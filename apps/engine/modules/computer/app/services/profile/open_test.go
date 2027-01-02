package profile

import (
	"context"
	"errors"
	"slices"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
)

func command(claimed, host string, valid bool) OpenProfileCommand {
	return OpenProfileCommand{
		StateDirectory: "/state",
		ComputerID:     claimed,
		Home:           "/home",
		HostLifetimeID: host,
		Valid:          valid,
	}
}

func TestOpenTakesTheComputerAndSaysHowTheProfileWasOpened(t *testing.T) {
	bound := profile.Binding{
		ProfileID: "p",
		Root:      "/r",
		Device:    1,
		Inode:     2,
	}
	read := []string{"newer", "home", "saved", "recorded"}
	for name, c := range map[string]struct {
		fake    fake
		claimed string
		host    string
		want    OpenProfileResult
		calls   []string
	}{
		"a made computer": {
			fake: fake{
				made: "n",
				opened: repoport.OpenedProfile{
					Binding:   bound,
					Create:    true,
					Mutations: true,
				},
			},
			host: "h",
			want: OpenProfileResult{
				Binding:           bound,
				ComputerID:        "n",
				StoreMode:         "create",
				SettingsMutations: true,
			},
			calls: []string{"new", "open n"},
		},
		"a claimed new computer": {
			claimed: "c",
			want: OpenProfileResult{
				ComputerID: "c",
				StoreMode:  "open",
			},
			calls: []string{"valid", "open c"},
		},
		"the recorded computer": {
			fake: fake{
				recorded:   "r",
				invalidNew: true,
				opened:     repoport.OpenedProfile{Mutations: true},
			},
			want: OpenProfileResult{
				ComputerID: "r",
				StoreMode:  "open",
			},
			calls: []string{"open r"},
		},
		"the saved computer": {
			fake:    fake{saved: "s"},
			claimed: "s",
			host:    "h",
			want: OpenProfileResult{
				ComputerID:    "s",
				StoreMode:     "open",
				SavedSettings: true,
			},
			calls: []string{"open s"},
		},
	} {
		got, err := c.fake.service().OpenProfile(context.Background(), command(c.claimed, c.host, true))
		if err != nil || *got != c.want || !slices.Equal(c.fake.calls, append(slices.Clone(read), c.calls...)) {
			t.Error(name, got, err, c.fake.calls)
		}
	}
}

// Every refusal ends the opening where it arose, in this order.
func TestOpenRefusesInOrder(t *testing.T) {
	refused := errors.New("refused")
	for name, c := range map[string]struct {
		fake    fake
		claimed string
		invalid bool
		want    error
		calls   []string
	}{
		"a newer profile":        {fake: fake{newer: refused}, want: refused, calls: []string{"newer"}},
		"newer before arguments": {fake: fake{newer: refused}, invalid: true, want: refused, calls: []string{"newer"}},
		"the arguments":          {invalid: true, want: domain.ErrProfileBinding, calls: []string{"newer"}},
		"the home":               {fake: fake{home: refused}, want: refused, calls: []string{"newer", "home"}},
		"no state directory": {
			fake:  fake{unread: domain.ErrProfileStorage},
			want:  domain.ErrProfileStorage,
			calls: []string{"newer", "home", "saved"},
		},
		"unread settings": {
			fake:  fake{unread: refused},
			want:  domain.ErrProfileSettings,
			calls: []string{"newer", "home", "saved"},
		},
		"unsafe settings": {
			fake:  fake{unread: domain.ErrSettingsUnsafe},
			want:  domain.ErrSettingsUnsafe,
			calls: []string{"newer", "home", "saved"},
		},
		"another computer": {
			fake:    fake{recorded: "r"},
			claimed: "c",
			want:    domain.ErrProfileComputer,
			calls:   []string{"newer", "home", "saved", "recorded"},
		},
		"an invalid new computer": {
			fake:    fake{invalidNew: true},
			claimed: "c",
			want:    domain.ErrProfileBinding,
			calls:   []string{"newer", "home", "saved", "recorded", "valid"},
		},
		"the opening": {
			fake: fake{
				recorded:   "r",
				unopenable: refused,
			},
			want:  refused,
			calls: []string{"newer", "home", "saved", "recorded", "open r"},
		},
	} {
		got, err := c.fake.service().OpenProfile(context.Background(), command(c.claimed, "h", !c.invalid))
		if got != nil || err != c.want || !slices.Equal(c.fake.calls, c.calls) {
			t.Error(name, got, err, c.fake.calls)
		}
	}
}
