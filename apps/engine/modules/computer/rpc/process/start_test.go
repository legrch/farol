package process

import "testing"

func TestStartRefusesWhatItDidByHand(t *testing.T) {
	for name, change := range map[string]func() (string, string){
		"absolute": func() (string, string) { return "/work", private },
		"above":    func() (string, string) { return "../work", private },
		"nul":      func() (string, string) { return ".", private + "\x00" },
	} {
		r, body := route(t), startBody()
		body.RelativeCwd, body.Command = change()
		out, err := r.call(t, t.Context(), "computer.process.start", "operation", encoded(t, body))
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || r.built != 0 || r.checked != 0 {
			t.Fatal(name, out, err)
		}
	}
}
