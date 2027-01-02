package codex

import (
	"strings"
	"testing"
)

const daemonSaid = `{"status":"started","backend":"pid","pid":5724,"managedCodexPath":"/h/packages/app-server-daemon/current/bin/codex","managedCodexVersion":"0.180.0","socketPath":"/h/app-server-control/app-server-control.sock","cliVersion":"0.180.0","appServerVersion":"0.180.0"}`

func TestReadDaemonTakesTheOneObjectWithAStatus(t *testing.T) {
	for name, output := range map[string]string{
		"alone":          daemonSaid,
		"after logs":     "Installing daemon from CLI version 0.180.0\n{\"stage\":\"install\",\"event\":\"done\"}\n" + daemonSaid + "\n",
		"before logs":    daemonSaid + "\n{not json\n{\"stage\":\"ready\"}\n",
		"over lines":     "log\n" + strings.ReplaceAll(daemonSaid, ",", ",\n  "),
		"an extra field": strings.Replace(daemonSaid, "{", `{"later":{"a":[1]},`, 1),
	} {
		answer, read := ReadDaemon([]byte(output))
		server, admitted := answer.Judge("/h")
		want := Server{
			Socket:      "/h/app-server-control/app-server-control.sock",
			ManagedPath: "/h/packages/app-server-daemon/current/bin/codex",
			Version:     "0.180.0",
		}
		if !read || !admitted || server != want {
			t.Error(name, read, admitted, server)
		}
	}
	for name, output := range map[string]string{
		"nothing":          "",
		"plain text":       "app server is not running\n",
		"cut":              daemonSaid[:40],
		"no status":        `{"stage":"install"}`,
		"no text":          `{"status":1}`,
		"two objects":      daemonSaid + "\n" + daemonSaid,
		"a member twice":   strings.Replace(daemonSaid, "{", `{"status":"running",`, 1),
		"too much":         daemonSaid + strings.Repeat("\n", DaemonOutput),
		"not at line head": "said " + daemonSaid,
	} {
		if _, read := ReadDaemon([]byte(output)); read {
			t.Error(name)
		}
	}
}

func TestJudgeAdmitsOnlyTheServerOfThisHome(t *testing.T) {
	changed := func(old, replacement string) DaemonAnswer {
		t.Helper()
		if !strings.Contains(daemonSaid, old) {
			t.Fatal("no ", old)
		}
		answer, read := ReadDaemon([]byte(strings.Replace(daemonSaid, old, replacement, 1)))
		if !read {
			t.Fatal("unread ", replacement)
		}
		return answer
	}
	for name, change := range map[string][2]string{
		"stopped":          {`"started"`, `"stopped"`},
		"another backend":  {`"pid","pid"`, `"launchd","pid"`},
		"another name":     {`current/bin/codex`, `releases/one/bin/codex`},
		"another socket":   {`app-server-control.sock`, `other.sock`},
		"outside":          {`/h/packages/app-server-daemon/current`, `/h/packages/other`},
		"a way outside":    {`app-server-daemon/current`, `app-server-daemon/../other`},
		"another version":  {`"appServerVersion":"0.180.0"`, `"appServerVersion":"0.181.0"`},
		"no version":       {`,"appServerVersion":"0.180.0"`, ``},
		"no versions":      {`"managedCodexVersion":"0.180.0",`, ``},
		"no managed path":  {`"managedCodexPath"`, `"other"`},
		"a name of a kind": {`"socketPath"`, `"SocketPath"`},
	} {
		if server, admitted := changed(change[0], change[1]).Judge("/h"); admitted {
			t.Error(name, server)
		}
	}
	if _, admitted := changed(`"started"`, `"running"`).Judge("/other"); admitted {
		t.Error("another home")
	}
	for _, status := range []string{"started", "alreadyRunning", "running"} {
		if !changed(`"started"`, `"`+status+`"`).Running() {
			t.Error(status)
		}
	}
	if server, admitted := changed(`"pid":5724,`, ``).Judge("/h"); !admitted {
		t.Error("without a process number", server, admitted)
	}
	for status, stopped := range map[string]bool{
		"stopped":    true,
		"notRunning": true,
		"running":    false,
		"starting":   false,
	} {
		if answer := changed(`"started"`, `"`+status+`"`); answer.Stopped() != stopped {
			t.Error(status)
		}
	}
}
