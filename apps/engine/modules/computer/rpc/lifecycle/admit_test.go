//go:build darwin || linux

package lifecycle

import "testing"

func TestAConnectionServesNothingBeforeItJoinedOrAfterItLeft(t *testing.T) {
	p := compose(t)
	c := p.connect(t)
	unjoined := "refused COMPUTER_MCP_MEMBER_UNJOINED"
	refused := func() {
		t.Helper()
		expect(t, c.write(t), unjoined)
		expect(t, c.call(t, "computer.process.start", "operation-start", struct{}{}), unjoined)
		expect(t, c.call(t, "operation.log.append", "", struct{}{}), unjoined)
		expect(t, c.call(t, "computer.member.observe", "", struct{}{}), unjoined)
		if c.calls != 0 || c.logged != 0 {
			t.Fatal("a refused call reached its owner")
		}
	}
	refused()
	expect(t, c.leave(t, false), unjoined)
	expect(t, c.join(t, a), "refused COMPUTER_MCP_LIFECYCLE_UNPREPARED")
	refused()
	p.prepare(t, a)
	expect(t, c.join(t, a), "ok")
	expect(t, c.join(t, a), "refused COMPUTER_MCP_MEMBER_JOINED")
	expect(t, c.write(t), "ok")
	expect(t, c.call(t, "operation.log.append", "", struct{}{}), "ok")
	if p.instances(t) != 1 {
		t.Fatal("one connection is one member")
	}
	expect(t, c.leave(t, false), "ok")
	if p.instances(t) != 0 {
		t.Fatal("a member that left keeps no marker")
	}
	c.calls, c.logged = 0, 0
	refused()
	expect(t, c.join(t, a), "refused COMPUTER_MCP_MEMBER_JOINED")
	c.end()
}

func TestAStaleDigestCannotJoin(t *testing.T) {
	p := compose(t)
	p.prepare(t, a)
	p.prepare(t, b)
	expect(t, p.connect(t).join(t, a), "refused COMPUTER_MCP_LIFECYCLE_REVOKED")
	expect(t, p.connect(t).join(t, b), "ok")
}

func TestACoreWithoutALaunchRootAdmitsNoMember(t *testing.T) {
	c := over(t, owners{})
	expect(t, c.join(t, a), "unavailable COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
	expect(t, c.write(t), "refused COMPUTER_MCP_MEMBER_UNJOINED")
	c.end()
}
