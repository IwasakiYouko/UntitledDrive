// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"slices"
	"syscall"
	"testing"
)

func TestPackConfirm(t *testing.T) {
	f := seeded(t)
	stop := run(t, f.root, request{Items: second(), Stop: "commit-replaced"})
	if len(stop.Acks) != 0 || slices.Contains(stop.Steps, "commit-durable") {
		t.Fatal("missed unsynced index")
	}
	id := uint64(3)
	same := readOnlyWindow(t, f)
	// No writer or recovering parent has synced the replacement.
	queryID(t, f, id, "visible")
	queryID(t, f, 99, "invisible")
	same()
	failed := refuse(t, f.root, request{Confirm: &id, Fail: "confirm-sync"})
	if failed.Failure != syscall.EIO.Error() || !slices.Equal(failed.Steps, []string{"confirm-sync"}) ||
		failed.Confirm == nil || failed.Confirm.State != "unknown" || failed.Confirm.Receipt != nil {
		t.Fatal("confirmation escaped failed sync")
	}
	same()
	if confirmID(t, f, id) != f.index(t).Rows[2] {
		t.Fatal("lost original receipt")
	}
	same()

	// Shared readers coexist, but even a healthy Confirm needs exclusive locks.
	reader, err := openReader(f.root, false)
	must(t, err)
	defer reader.close()
	queryID(t, f, id, "visible")
	unknownConfirm(t, f, request{Confirm: &id}, syscall.EWOULDBLOCK)
	same()
}

// No pending rows. Guard and index differ by exactly the first tombstone.
func checkOneAhead(t *testing.T, f tree) {
	t.Helper()
	id, other := uint64(1), uint64(2)
	same := readOnlyWindow(t, f)
	got := success(t, f.root, request{Read: []uint64{id, other}})
	if got.Reads[0].State != "unknown" || got.Reads[0].Status != 0 || len(got.Reads[0].Data) != 0 ||
		got.Reads[1].Status != 200 || !bytes.Equal(got.Reads[1].Data, first()[1].Data) {
		t.Fatal("deletion exposed target or hid healthy neighbor")
	}
	queryID(t, f, id, "unknown")
	queryID(t, f, other, "visible")
	unknownConfirm(t, f, request{Confirm: &id}, errGuard)
	unknownConfirm(t, f, request{Confirm: &other}, errGuard)
	same()
	before := snapshot(t, f)
	for _, req := range []request{{Items: second()}, {Recover: true}, {Delete: &other}, {Items: first()}} {
		if got := refuse(t, f.root, req); got.Failure != errGuard.Error() || len(got.Steps) != 0 {
			t.Fatal(got)
		}
		before()
	}
}

func retryDeletion(t *testing.T, f tree) {
	t.Helper()
	id := uint64(1)
	before := snapshot(t, f)
	failed := refuse(t, f.root, request{Delete: &id, Fail: "delete-retry-sync"})
	if failed.Failure != syscall.EIO.Error() || !slices.Equal(failed.Steps, []string{"delete-retry-sync"}) {
		t.Fatal(failed)
	}
	before()
	guardBefore := read(t, f.guard())
	done := success(t, f.root, request{Delete: &id})
	if !slices.Equal(done.Steps, []string{"delete-retry-sync", "delete-retry-durable", "delete-temp", "delete-replaced", "delete-sync", "delete-durable"}) ||
		!bytes.Equal(guardBefore, read(t, f.guard())) {
		t.Fatal("retry rewrote guard or missed directory sync")
	}
}

func guardIDs(t *testing.T, f tree, want ...uint64) {
	t.Helper()
	var env struct {
		Guard guard
		Sum   [32]byte
	}
	must(t, json.Unmarshal(read(t, f.guard()), &env))
	raw, err := json.Marshal(env.Guard)
	must(t, err)
	if env.Guard.Version != 2 || sha256.Sum256(raw) != env.Sum || !slices.Equal(env.Guard.Deleted, want) {
		t.Fatal("wrong protection version, deletion set or checksum")
	}
}

func checkDeleted(t *testing.T, f tree, pack []byte) {
	t.Helper()
	before := snapshot(t, f)
	guardIDs(t, f, 1)
	id := uint64(1)
	m := f.index(t)
	want, err := guardBytes(m, m.Last)
	must(t, err)
	if !m.Rows[0].Deleted || m.DeletedBytes != int64(m.Rows[0].Size) || !bytes.Equal(want, read(t, f.guard())) || !bytes.Equal(pack, read(t, f.pack)) {
		t.Fatal("wrong tombstone, guard, accounting or content")
	}
	same := readOnlyWindow(t, f)
	got := success(t, f.root, request{Read: []uint64{1, 2}})
	if got.Reads[0].Status != 404 || len(got.Reads[0].Data) != 0 || got.Reads[1].Status != 200 || !bytes.Equal(got.Reads[1].Data, first()[1].Data) {
		t.Fatal("wrong visibility")
	}
	queryID(t, f, id, "invisible")
	same()
	if again := success(t, f.root, request{Delete: &id}); len(again.Steps) != 0 {
		t.Fatal("duplicate deletion wrote again")
	}
	before()
}

func TestPackDeleteRestart(t *testing.T) {
	for _, step := range []string{"delete-guard-temp", "delete-guard-replaced", "delete-guard-durable", "delete-temp", "delete-replaced", "delete-guard-sync", "delete-sync"} {
		t.Run(step, func(t *testing.T) {
			f := seeded(t)
			pack, meta, guard := read(t, f.pack), read(t, f.meta), read(t, f.guard())
			id := uint64(1)
			req := request{Delete: &id, Stop: step}
			if step == "delete-guard-sync" || step == "delete-sync" {
				req.Fail, req.Stop = step, ""
			}
			got := run(t, f.root, req)
			if len(got.Acks) != 0 || got.Steps[len(got.Steps)-1] != step || req.Fail != "" && got.Failure != syscall.EIO.Error() {
				t.Fatalf("missed barrier %s: %+v", step, got)
			}
			if !bytes.Equal(pack, read(t, f.pack)) {
				t.Fatal("deletion modified pack")
			}
			switch step {
			case "delete-guard-temp":
				unchanged(t, f, pack, meta)
				if !bytes.Equal(guard, read(t, f.guard())) {
					t.Fatal("adopted temporary guard")
				}
				same := readOnlyWindow(t, f)
				queryID(t, f, id, "visible")
				same()
				retry := success(t, f.root, request{Delete: &id})
				if !slices.Equal(retry.Steps, []string{"delete-guard-temp", "delete-guard-replaced", "delete-guard-sync", "delete-guard-durable", "delete-temp", "delete-replaced", "delete-sync", "delete-durable"}) {
					t.Fatal(retry)
				}
			case "delete-replaced", "delete-sync":
				if !f.index(t).Rows[0].Deleted {
					t.Fatal("missing visible replacement")
				}
			default:
				unchanged(t, f, pack, meta)
				if bytes.Equal(guard, read(t, f.guard())) || step == "delete-guard-sync" && slices.Contains(got.Steps, "delete-temp") {
					t.Fatal("wrong guard barrier")
				}
				checkOneAhead(t, f)
				retryDeletion(t, f)
			}
			checkDeleted(t, f, pack)
		})
	}
}

func rejectPack(t *testing.T, f tree) {
	t.Helper()
	same := readOnlyWindow(t, f)
	for _, id := range []uint64{1, 2} {
		got := refuse(t, f.root, request{Read: []uint64{id}, Query: &id})
		if got.Failure != errGuard.Error() || len(got.Reads) != 0 || got.Query != "unknown" || got.Confirm != nil {
			t.Fatalf("untrusted visibility %+v", got)
		}
		unknownConfirm(t, f, request{Confirm: &id}, errGuard)
		same()
	}
	frozen(t, f, errGuard)
}

// Change just one durable file, with no external restore signal.
func TestPackDeleteRollback(t *testing.T) {
	for _, kind := range []string{"same-batch", "pending-committed", "pending-cleared", "two-deletes", "guard-only", "old-format"} {
		t.Run(kind, func(t *testing.T) {
			f := seeded(t)
			old, guardBefore := read(t, f.meta), read(t, f.guard())
			switch kind {
			case "pending-committed":
				old = success(t, f.root, request{Items: second(), Capture: true}).Saved
			case "pending-cleared":
				old = run(t, f.root, request{Items: second(), Stop: "first-body", Capture: true}).Saved
				success(t, f.root, request{Recover: true})
			case "old-format":
				// Exact previous schema with a valid checksum and the right identity.
				m := f.index(t)
				type previous struct {
					Version       int
					Pack          string
					Device, Inode uint64
					Token         string
					Batch         batch
				}
				v := previous{1, m.Pack, m.Device, m.Inode, m.Token, m.Last}
				body, err := json.Marshal(v)
				must(t, err)
				raw, err := json.Marshal(struct {
					Guard previous
					Sum   [32]byte
				}{v, sha256.Sum256(body)})
				must(t, err)
				must(t, os.WriteFile(f.guard(), raw, 0600))
				rejectPack(t, f)
				return
			}
			pack := read(t, f.pack)
			id := uint64(1)
			success(t, f.root, request{Delete: &id})
			if kind == "two-deletes" {
				other := uint64(2)
				success(t, f.root, request{Delete: &other})
				guardIDs(t, f, 1, 2)
			}
			if !bytes.Equal(pack, read(t, f.pack)) || !f.index(t).Rows[0].Deleted {
				t.Fatal("deletion fixture")
			}
			if kind == "guard-only" {
				must(t, os.WriteFile(f.guard(), guardBefore, 0600))
			} else {
				must(t, os.WriteFile(f.meta, old, 0600))
			}
			m := f.index(t)
			if kind == "same-batch" {
				checkOneAhead(t, f)
				retryDeletion(t, f)
				checkDeleted(t, f, pack)
				success(t, f.root, request{Items: second()})
				extended := read(t, f.pack)
				if len(extended) != 131 || !bytes.HasPrefix(extended, pack) {
					t.Fatal("append overwrote deleted extent")
				}
				checkDeleted(t, f, extended)
				got := success(t, f.root, request{Read: []uint64{3, 4}})
				for i, it := range second() {
					if !bytes.Equal(got.Reads[i].Data, it.Data) {
						t.Fatal("lost appended body")
					}
				}
				return
			}
			if kind == "pending-committed" || kind == "pending-cleared" {
				if len(m.Pending) != 2 || (kind == "pending-committed") != (int64(len(pack)) == m.Next.After) ||
					(kind == "pending-cleared") != (int64(len(pack)) == m.Last.After) {
					t.Fatal("wrong pending rollback")
				}
			}
			rejectPack(t, f)
			t.Logf("%s: %d -> %d, no restore flag", kind, len(pack), len(read(t, f.pack)))
		})
	}
}
