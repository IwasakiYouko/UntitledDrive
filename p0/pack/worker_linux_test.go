// SPDX-License-Identifier: AGPL-3.0-only

package pack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"
)

type request struct {
	Items                      []item
	Read                       []uint64
	Delete                     *uint64
	Stop, Fail                 string
	Recover, Restored, Capture bool
	Query, Confirm             *uint64
	Pipe                       string
	Limit                      int64 // Nonzero selects the pack set.
}

type result struct {
	Steps             []string
	Ready, Failure    string
	Acks              []entry
	Reads             []response
	Saved, SavedGuard []byte
	Query             visibility `json:",omitempty"`
	Confirm           *outcome   `json:",omitempty"`
}

// Send each receipt separately. A barrier or exit report cannot stand in
// for a receipt that never crossed the pipe.
type message struct {
	Ack    *entry
	Report *result
}

func worker(req request, out *result) error {
	if req.Limit != 0 {
		return setWorker(req, out)
	}
	if req.Query != nil || len(req.Read) > 0 {
		if req.Query != nil {
			out.Query = "unknown"
		}
		r, err := openReader(".", req.Restored)
		if err != nil {
			return err
		}
		defer r.close()
		for _, f := range []*os.File{r.ssd, r.packs, r.file} {
			flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETFL, 0)
			if errno != 0 || flags&(syscall.O_ACCMODE|syscall.O_APPEND) != syscall.O_RDONLY {
				return errors.New("expected read-only descriptors")
			}
		}
		if req.Query != nil {
			out.Query = r.query(*req.Query)
		}
		for _, id := range req.Read {
			out.Reads = append(out.Reads, r.read(id))
		}
		return nil
	}
	point := func(step string) error {
		out.Steps = append(out.Steps, step)
		if req.Capture && step == "reserved-durable" {
			saved, err := os.ReadFile("ssd/" + metaName)
			if err != nil {
				return err
			}
			out.Saved = saved
			out.SavedGuard, err = os.ReadFile("hdd/packs/" + guardName)
			if err != nil {
				return err
			}
		}
		if step == req.Fail {
			return syscall.EIO
		}
		if step == req.Stop {
			out.Ready = step
			if err := json.NewEncoder(os.Stdout).Encode(message{Report: out}); err != nil {
				return err
			}
			// Do not consume any residual bytes from the JSON input pipe.
			// Only the parent's verified SIGKILL counts. The fallback exceeds
			// its 15 s deadline and prevents an orphan from waiting forever.
			time.Sleep(20 * time.Second)
			return errors.New("crash barrier expired")
		}
		return nil
	}
	if req.Confirm != nil {
		confirmation, err := confirm(".", *req.Confirm, req.Restored, point)
		out.Confirm = &confirmation
		return err
	}
	s, err := openStore(".")
	if err != nil {
		return err
	}
	defer s.close()
	s.restored = req.Restored
	s.point = point
	// Inject a real, short append to the first or second record. A kill leaves
	// exactly those bytes; the error variant exercises the short write path.
	nwrite := 0
	s.write = func(b []byte) (int, error) {
		nwrite++
		step := ""
		switch nwrite {
		case 1:
			step = "first-header"
		case 2:
			step = "first-body"
		case 3:
			step = "partial-header"
		case 4:
			step = "partial-body"
			if req.Stop == "off-center" {
				step = req.Stop
			}
		}
		if step != "" && (req.Stop == step || req.Fail == step) {
			cut := len(b) / 2
			if step == "off-center" {
				cut = len(b) / 3
			}
			n, err := s.file.Write(b[:cut])
			if err == nil && req.Stop == step {
				err = s.point(step)
			}
			return n, err
		}
		return s.file.Write(b)
	}
	if req.Recover {
		return s.recover()
	}
	if req.Delete != nil {
		return s.markDeleted(*req.Delete)
	}
	if len(req.Items) == 0 {
		_, err = s.inspect(false)
		return err
	}
	results, err := s.commit(req.Items)
	if err != nil {
		return err
	}
	receipts := os.Stdout
	if req.Pipe != "" {
		receipts = os.NewFile(3, "receipt")
		defer receipts.Close()
	}
	for _, e := range results {
		if err = json.NewEncoder(receipts).Encode(message{Ack: &e}); err != nil {
			if errors.Is(err, syscall.EPIPE) {
				return syscall.EPIPE
			}
			return err
		}
		if err = s.point("ack"); err != nil {
			return err
		}
	}
	return nil
}

func TestPackWorker(t *testing.T) {
	if os.Getenv("P0_PACK_CHILD") != "yes" {
		return
	}
	var req request
	must(t, json.NewDecoder(os.Stdin).Decode(&req))
	var got result
	if err := worker(req, &got); err != nil {
		got.Failure = err.Error()
	}
	must(t, json.NewEncoder(os.Stdout).Encode(message{Report: &got}))
}

func run(t *testing.T, root string, req request) result {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPackWorker$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "P0_PACK_CHILD=yes")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	must(t, err)
	defer in.Close()
	out, err := cmd.StdoutPipe()
	must(t, err)
	var pipe *os.File
	if req.Pipe != "" {
		rd, wr, err := os.Pipe()
		must(t, err)
		defer wr.Close()
		cmd.ExtraFiles = []*os.File{wr}
		if req.Pipe == "closed" {
			must(t, rd.Close())
		} else {
			pipe = rd
			defer rd.Close()
		}
	}
	must(t, cmd.Start())
	if req.Pipe != "" {
		must(t, cmd.ExtraFiles[0].Close())
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()
	must(t, json.NewEncoder(in).Encode(req))
	decoder := json.NewDecoder(out)
	var got result
	var acks []entry
	for {
		var msg message
		must(t, decoder.Decode(&msg))
		if (msg.Report == nil) == (msg.Ack == nil) {
			t.Fatal("invalid worker message")
		}
		if msg.Report != nil {
			got = *msg.Report
			got.Acks = acks
			break
		}
		if len(acks) >= len(req.Items) || msg.Ack.ID != req.Items[len(acks)].ID {
			t.Fatal("unexpected receipt")
		}
		acks = append(acks, *msg.Ack)
	}
	if req.Stop != "" {
		if got.Ready != req.Stop || got.Failure != "" || !slices.Contains(got.Steps, req.Stop) {
			t.Fatalf("missed %s: %+v", req.Stop, got)
		}
		must(t, cmd.Process.Kill())
	}
	_, _ = io.Copy(io.Discard, out)
	err = cmd.Wait()
	waited = true
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	if req.Stop != "" {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("expected SIGKILL: %v", err)
		}
		t.Logf("PID %d confirmed SIGKILL at %s, acks=%d", cmd.Process.Pid, req.Stop, len(got.Acks))
	} else if err != nil {
		t.Fatalf("worker: %v %s", err, stderr.String())
	}
	if pipe != nil {
		// No reads until the writer has been killed and reaped.
		var queued message
		must(t, json.NewDecoder(pipe).Decode(&queued))
		if queued.Ack == nil || queued.Ack.ID != req.Items[0].ID {
			t.Fatal("missing queued receipt")
		}
		t.Logf("receipt %d read only after writer exit", queued.Ack.ID)
	}
	t.Logf("PID %d read=%v query=%s confirm=%t steps=%v acks=%d failure=%q", cmd.Process.Pid, req.Read, got.Query, req.Confirm != nil, got.Steps, len(got.Acks), got.Failure)
	return got
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func success(t *testing.T, root string, req request) result {
	t.Helper()
	got := run(t, root, req)
	if got.Failure != "" || len(got.Acks) != len(req.Items) || len(got.Reads) != len(req.Read) {
		t.Fatalf("unexpected worker result %+v", got)
	}
	return got
}

func refuse(t *testing.T, root string, req request) result {
	t.Helper()
	got := run(t, root, req)
	if got.Failure == "" || len(got.Acks) != 0 {
		t.Fatalf("expected rejection: %+v", got)
	}
	return got
}
