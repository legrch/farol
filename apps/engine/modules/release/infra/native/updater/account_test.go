//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"os/user"
	"strconv"
	"testing"
)

func TestHomeOfTheAccount(t *testing.T) {
	const home = "/Users/fixture"
	t.Setenv("HOME", "/Users/ambient")
	for _, name := range []string{"valid", "root", "different effective uid", "lookup error", "missing account", "different uid", "empty home", "relative home", "unclean home", "during lookup"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			uid, effective := 501, 501
			account := &user.User{Uid: "501", HomeDir: home}
			switch name {
			case "root":
				uid, effective = 0, 0
				account.Uid = "0"
			case "different effective uid":
				effective = 502
			case "missing account":
				account = nil
			case "different uid":
				account.Uid = "502"
			case "empty home":
				account.HomeDir = ""
			case "relative home":
				account.HomeDir = "Users/fixture"
			case "unclean home":
				account.HomeDir += "/."
			}
			got, err := homeOf(ctx, uid, effective, func(id string) (*user.User, error) {
				if id != "501" {
					t.Fatal("looked up an inadmissible account")
				}
				if name == "during lookup" {
					cancel()
				}
				if name == "lookup error" {
					return account, os.ErrNotExist
				}
				return account, nil
			})
			if name == "valid" && (err != nil || got != home) || name != "valid" && (err == nil || got != "") {
				t.Fatal(got, err)
			}
		})
	}
}

func TestAccountHomeIsNotTheEnvironment(t *testing.T) {
	t.Setenv("HOME", "/Users/ambient")
	owner, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skip("no account database")
	}
	got, err := (Account{}).Home(t.Context())
	if os.Getuid() > 0 && (err != nil || got != owner.HomeDir) || got == "/Users/ambient" {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := (Account{}).Home(ctx); err == nil || got != "" {
		t.Fatal(got, err)
	}
}
