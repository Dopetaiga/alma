package threadshttp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/routetest"
)

// Older steers could share a parent with the answer that continued the
// conversation. Both were already visible, in distinct slots. Exercise
// DELETE and successive GETs: the first GET alone used to look correct.
func TestDeleteTailKeepsActivePath(t *testing.T) {
	for _, c := range []struct {
		name                 string
		continued, deleted   int
		showSteer, showReply bool
	}{
		{"one", 133, 1, true, true},
		{"several", 133, 10, true, true},
		{"pages", 400, 1, true, true},
		{"equal branches", 2, 1, true, true},
		{"short selected", 133, 1, true, false},
		{"long selected", 133, 1, false, true},
		{"linear", 0, 1, false, false},
		{"no deletion", 133, 0, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, reg, _ := setupB22(t, nil)
			thread(t, db, "t", "T", "{}")
			chain := func(prefix, parent string, n int) []string {
				var ids []string
				for i := range n {
					id := fmt.Sprintf("%s%d", prefix, i)
					row(t, db, id, "t", parent, t1, fmt.Sprintf(`{"id":"%s","role":"assistant","parts":[]}`, id))
					ids = append(ids, id)
					parent = id
				}
				return ids
			}
			want := chain("m", "", 15)
			if c.continued > 0 {
				steer := chain("steer", "m14", 2)
				reply := chain("reply", "m14", c.continued)
				if c.showSteer {
					want = append(want, steer...)
				}
				if c.showReply {
					want = append(want, reply...)
				}
			}
			tail := chain("tail", want[len(want)-1], c.deleted)
			path := slices.Concat(want, tail)
			exec(t, db, `UPDATE chat_threads SET metadata = ?`, `{"activePath":`+js(strs(path))+`,"_activePathRebuilt":true}`)
			for _, id := range tail {
				routetest.Want(t, reg, "DELETE", "/api/messages/"+id, "", 204)
			}

			if len(want) > 300 {
				start := len(want) - 300
				last := routetest.Obj(t, reg, "GET", "/api/threads/t?tail=300", "", 200)
				if last.Val("messagesOffset") != float64(start) || last.Val("messagesTotal") != float64(len(want)) || g458IDs(last) != strings.Join(want[start:], ",") {
					t.Fatal("wrong tail page")
				}
				first := routetest.Obj(t, reg, "GET", "/api/threads/t?before="+want[start]+"&limit=300", "", 200)
				if first.Val("messagesOffset") != float64(0) || first.Val("messagesTotal") != float64(len(want)) || g458IDs(first) != strings.Join(want[:start], ",") {
					t.Fatal("wrong earlier page")
				}
				routetest.Obj(t, reg, "GET", "/api/threads/t?before=tail0", "", 409)
			}
			for i := 1; i <= 3; i++ {
				got := routetest.Obj(t, reg, "GET", "/api/threads/t", "", 200)
				if ids := g458IDs(got); ids != strings.Join(want, ",") {
					t.Fatalf("read %d: got %d messages (%s), want original %d", i, len(got.Val("messages").([]any)), ids, len(want))
				}
				var stored string
				if err := db.QueryRow(`SELECT json_extract(metadata, '$.activePath') FROM chat_threads WHERE id = 't'`).Scan(&stored); err != nil || stored != js(strs(want)) {
					t.Fatalf("read %d stored %s: %v", i, stored, err)
				}
			}
		})
	}
}

// A previous read may already have dropped the deleted IDs. Only that
// second pass (explicit false) has a prior selection to protect. An
// unmarked path still follows branch-both-in-path in the G7 contract.
func TestMigrateAfterPathCleanup(t *testing.T) {
	for _, c := range []struct{ name, path, want string }{
		{"already cleaned", "u,a,b2,b3,u2,a3", "u,a,b2,b3,u2,a3"},
		{"first migration", "u,a,b2,u2", "u,a,u2,a3"},
		{"missing ancestor", "u,a,b3,u2", "u,a,u2,a3"},
		{"reversed ancestry", "u,a,b3,b2,u2", "u,a,u2,a3"},
		{"prefix", "u,a,u2", "u,a,u2,a3"},
		{"retry versions", "u,a,u2,retry", "u,a,retry"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, _, _ := setupB22(t, nil)
			settled(t, db)
			row(t, db, "u2", "t", "a", t1, userHello)
			row(t, db, "a3", "t", "u2", t1, asstMsg)
			row(t, db, "b2", "t", "a", t2, userHello)
			row(t, db, "b3", "t", "b2", t2, asstMsg)
			row(t, db, "retry", "t", "a", t2, userHello)
			exec(t, db, `UPDATE chat_messages SET slot_id = 'u2' WHERE id = 'retry'`)
			meta := `{"activePath":` + js(strs(strings.Split(c.path, ",")))
			if c.name != "first migration" {
				meta += `,"_activePathRebuilt":false`
			}
			exec(t, db, `UPDATE chat_threads SET metadata = ?`, meta+"}")
			got, err := ReadThreadRepaired(context.Background(), db, "t")
			if err != nil || got == nil {
				t.Fatalf("read: %v", err)
			}
			if ids := g458IDs(got); ids != c.want {
				t.Fatalf("got %s, want %s", ids, c.want)
			}
		})
	}
}
