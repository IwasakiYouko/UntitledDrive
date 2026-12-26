// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

// The first two committed records remain readable. A complete or ambiguous
// tail gives neither a negative answer nor a receipt, even for an absent ID.
func preserveTail(t *testing.T, f tree, reason string) {
	t.Helper()
	before := snapshot(t, f)
	got := run(t, f.root, request{Recover: true})
	if got.Failure == "" {
		id := uint64(3)
		q := run(t, f.root, request{Confirm: &id})
		t.Fatalf("unsafe recovery: pack now %d bytes; Confirm(3)=%+v", len(read(t, f.pack)), q.Confirm)
	}
	if got.Failure != reason || len(got.Steps) != 0 {
		t.Fatalf("expected %q before mutation, got %+v", reason, got)
	}
	before()
	same := readOnlyWindow(t, f)
	reads := success(t, f.root, request{Read: []uint64{1, 2, 3, 4, 99}})
	for i, it := range first() {
		if reads.Reads[i].Status != 200 || !bytes.Equal(reads.Reads[i].Data, it.Data) {
			t.Fatal("old data unavailable")
		}
	}
	for i, id := range []uint64{3, 4, 99} {
		r := reads.Reads[i+2]
		if r.Status != 0 || r.State != "unknown" || len(r.Data) != 0 {
			t.Fatalf("unsafe read %d: %+v", id, r)
		}
		queryID(t, f, id, "unknown")
		unknownConfirm(t, f, request{Confirm: &id}, errPending)
	}
	id := uint64(1)
	unknownConfirm(t, f, request{Confirm: &id}, errPending)
	same()
	for _, req := range []request{{Items: second()}, {Delete: &id}, {Recover: true}} {
		res := refuse(t, f.root, req)
		if len(res.Steps) != 0 {
			t.Fatalf("unexpected writes: %+v", res)
		}
		before()
	}
	t.Logf("preserved %d bytes, recovery refusal %q; prior rows readable", len(read(t, f.pack)), reason)
}

// Use the writer's exact reservation and simultaneous guard snapshot. The
// newer pack is never replaced, and no request carries a restore signal.
func TestPackTailRollback(t *testing.T) {
	f := seeded(t)
	done := success(t, f.root, request{Items: second(), Capture: true})
	pack, current, guard := read(t, f.pack), read(t, f.meta), read(t, f.guard())
	idx := f.index(t)
	if len(pack) != 131 || len(done.Acks) != 2 || !slices.Equal(done.Acks, idx.Rows[2:]) {
		t.Fatal("missing acknowledged batch")
	}
	must(t, os.WriteFile(f.meta, done.Saved, 0600))
	must(t, os.WriteFile(f.guard(), done.SavedGuard, 0600))
	old := f.index(t)
	want, err := guardBytes(old, old.Last)
	must(t, err)
	if old.end() != 59 || old.Next != idx.Last || !bytes.Equal(want, done.SavedGuard) {
		t.Fatal("wrong rollback fixture")
	}
	t.Logf("before Recover: pack=%d boundary=%d acks=%d", len(pack), old.end(), len(done.Acks))
	preserveTail(t, f, errCompleteTail.Error())
	unchanged(t, f, pack, done.Saved)
	if !bytes.Equal(read(t, f.guard()), done.SavedGuard) {
		t.Fatal("guard replaced")
	}
	t.Logf("same batch: 131 -> %d; three files and tree unchanged", len(read(t, f.pack)))
	must(t, os.WriteFile(f.meta, current, 0600))
	must(t, os.WriteFile(f.guard(), guard, 0600))
	checkVisible(t, f, true)
	for i, it := range second() {
		if confirmID(t, f, it.ID) != done.Acks[i] {
			t.Fatal("wrong original receipt")
		}
	}
	t.Log("current pair restored: records 3 and 4 match original payloads and receipts")
}

// A record half the size of the original declaration, with identical ID
// and body prefix, ends exactly at the one modeled short-write cut.
func TestPackTailBoundary(t *testing.T) {
	for _, name := range []string{"shorter-batch", "full-corrupt", "wrong-digest", "damaged-first-cut", "snapshot", "beyond"} {
		t.Run(name, func(t *testing.T) {
			f := seeded(t)
			switch name {
			case "shorter-batch":
				short := second()[0]
				long := data(short.ID, string(short.Data)+string(short.Data))
				saved := run(t, f.root, request{Items: []item{long}, Capture: true, Stop: "reserved-durable"})
				success(t, f.root, request{Recover: true}) // Empty reservation only.
				done := success(t, f.root, request{Items: []item{short}})
				current := f.index(t)
				must(t, os.WriteFile(f.meta, saved.Saved, 0600))
				must(t, os.WriteFile(f.guard(), saved.SavedGuard, 0600))
				stale := f.index(t)
				if len(done.Acks) != 1 || current.Last.ID == stale.Next.ID || stale.HalfHashes[0] != done.Acks[0].Hash ||
					len(read(t, f.pack)) != int(stale.end())+headerSize+int(stale.Pending[0].Size)/2 {
					t.Fatal("wrong shorter-batch fixture")
				}
				preserveTail(t, f, errCompleteTail.Error())
			case "full-corrupt", "wrong-digest":
				run(t, f.root, request{Items: second(), Stop: "batch-synced"})
				m := f.index(t)
				if name == "full-corrupt" {
					flip(t, f.pack, m.end()+headerSize)
				} else {
					// Keep the bytes, header and CRC correct. Recompute the
					// enclosing checks so only the body SHA-256 disagrees.
					m.Pending[0].Hash[0] ^= 1
					m.Next.Digest = entriesHash(slices.Concat(m.Rows, m.Pending))
					must(t, m.validate())
					raw, err := encode(m)
					must(t, err)
					must(t, os.WriteFile(f.meta, raw, 0600))
				}
				preserveTail(t, f, "bad record header, CRC32C or SHA-256")
			case "damaged-first-cut":
				run(t, f.root, request{Items: second(), Stop: "first-body"})
				flip(t, f.pack, f.index(t).end()+headerSize)
				preserveTail(t, f, "unverified partial payload")
			case "snapshot":
				run(t, f.root, request{Items: second(), Stop: "first-body"})
				path := f.pack + ".snapshot"
				must(t, os.Link(f.pack, path))
				pack := read(t, path)
				if len(pack) != 85 {
					t.Fatal("expected otherwise recoverable first cut")
				}
				before := snapshot(t, f)
				id := uint64(1)
				for _, req := range []request{{Recover: true}, {Items: second()}, {Delete: &id}, {Read: []uint64{id}}} {
					if got := refuse(t, f.root, req); got.Failure != "unsafe pack" {
						t.Fatal(got)
					}
					before()
				}
				unknownConfirm(t, f, request{Confirm: &id}, nil)
				before()
				if !bytes.Equal(pack, read(t, path)) || !bytes.Equal(pack, read(t, f.pack)) {
					t.Fatal("snapshot truncated")
				}
			case "beyond":
				run(t, f.root, request{Items: second(), Stop: "batch-synced"})
				limit := f.index(t).Next.After
				if limit != 131 || int64(len(read(t, f.pack))) != limit {
					t.Fatal("expected a complete reservation")
				}
				preserveTail(t, f, errCompleteTail.Error())
				w, err := os.OpenFile(f.pack, os.O_APPEND|os.O_WRONLY, 0)
				must(t, err)
				_, err = w.Write([]byte{0})
				must(t, err)
				must(t, w.Close())
				if int64(len(read(t, f.pack))) != limit+1 {
					t.Fatal("expected exactly one unreserved byte")
				}
				rejectBeyond(t, f)
			}
			t.Logf("%s: retained %d bytes", name, len(read(t, f.pack)))
		})
	}
}

// A pack beyond the reservation contradicts the index even if its guard
// matches Last. Never answer from that index, including for old rows.
func rejectBeyond(t *testing.T, f tree) {
	t.Helper()
	unchanged := snapshot(t, f)
	same := readOnlyWindow(t, f)
	for _, id := range []uint64{1, 2, 3, 4, 5, 99} {
		q := run(t, f.root, request{Query: &id})
		r := run(t, f.root, request{Read: []uint64{id}})
		same()
		if q.Query != "unknown" || q.Failure != errBeyond.Error() || r.Failure != errBeyond.Error() ||
			len(q.Reads)+len(r.Reads)+len(q.Acks)+len(r.Acks)+len(q.Steps)+len(r.Steps) != 0 ||
			q.Confirm != nil || r.Confirm != nil {
			match := id == 1 && len(r.Reads) == 1 && bytes.Equal(r.Reads[0].Data, first()[0].Data)
			t.Fatalf("ID %d: Query=%s Read=%+v original body=%t failures=%q/%q", id, q.Query, r.Reads, match, q.Failure, r.Failure)
		}
		unknownConfirm(t, f, request{Confirm: &id}, errPending)
		same()
	}
	id := uint64(2)
	for _, req := range []request{{Recover: true}, {Items: []item{data(6, "later")}}, {Delete: &id}} {
		got := refuse(t, f.root, req)
		if got.Failure != errBeyond.Error() || len(got.Steps) != 0 {
			t.Fatalf("unexpected refusal: %+v", got)
		}
		unchanged()
	}
	t.Log("IDs 1,2,3,4,5,99: no visibility, body or receipt; recovery, append and delete refused; tree unchanged")
}

func TestPackBeyondRollback(t *testing.T) {
	f := seeded(t)
	done := success(t, f.root, request{Items: second(), Capture: true})
	committed := f.index(t)
	id := uint64(1)
	success(t, f.root, request{Delete: &id})
	fifth := data(5, "fifth")
	success(t, f.root, request{Items: []item{fifth}})
	pack, current, guard := read(t, f.pack), read(t, f.meta), read(t, f.guard())
	if len(pack) != 152 || !f.index(t).Rows[0].Deleted {
		t.Fatal("expected 152-byte pack after deletion and append")
	}
	must(t, os.WriteFile(f.meta, done.Saved, 0600))
	must(t, os.WriteFile(f.guard(), done.SavedGuard, 0600))
	old := f.index(t)
	want, err := guardBytes(old, old.Last)
	must(t, err)
	if old.Rows[0].Deleted || len(old.Pending) != 2 || old.Next != committed.Last || old.Next.After != 131 ||
		!bytes.Equal(want, read(t, f.guard())) || !bytes.Equal(pack, read(t, f.pack)) {
		t.Fatal("wrong pre-deletion reservation or guard")
	}
	t.Logf("without Restored: pack=%d Next.After=%d guard matches Last", len(pack), old.Next.After)
	rejectBeyond(t, f)

	must(t, os.WriteFile(f.meta, current, 0600))
	must(t, os.WriteFile(f.guard(), guard, 0600))
	same := readOnlyWindow(t, f)
	queryID(t, f, id, "invisible")
	got := success(t, f.root, request{Read: []uint64{1, 2, 3, 4, 5}})
	if got.Reads[0].Status != 404 || len(got.Reads[0].Data) != 0 {
		t.Fatal("deleted body exposed after restoring current metadata")
	}
	for i, it := range append(append(first(), second()...), fifth)[1:] {
		if r := got.Reads[i+1]; r.Status != 200 || !bytes.Equal(r.Data, it.Data) {
			t.Fatalf("healthy ID %d unavailable", it.ID)
		}
	}
	same()
	t.Log("current pair restored: ID 1 invisible/404, IDs 2-5 match original bodies")
}
