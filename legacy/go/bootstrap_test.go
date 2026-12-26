package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bootstrapEnvironment fixes the child environment for reproducible
// generations and drops memory/fault-injection knobs that would alter runtime
// behavior of the generated compiler.
func bootstrapEnvironment() []string {
	var env []string
	for _, entry := range os.Environ() {
		name := entry
		if i := strings.IndexByte(entry, '='); i >= 0 {
			name = entry[:i]
		}
		if strings.HasPrefix(name, "QIU_") || name == "TZ" || name == "SOURCE_DATE_EPOCH" {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "TZ=UTC", "SOURCE_DATE_EPOCH=0")
}

func runBootstrapStage(root, compiler, target, out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := []string{"emit-exe", "compiler/cli_dump.qiu", "--target", target, "-o", out}
	cmd := exec.CommandContext(ctx, compiler, args...)
	cmd.Dir = root
	cmd.Env = bootstrapEnvironment()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s timed out building %s", compiler, out)
		}
		return fmt.Errorf("%s %v: %w\nstdout: %s\nstderr: %s", compiler, args, err, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		return fmt.Errorf("%s %v produced output: stdout=%q stderr=%q", compiler, args, stdout.String(), stderr.String())
	}
	return nil
}

// TestBootstrapSelfHost generates the first Qiu compiler with the last Go
// compiler, then compiles the same source with generation 1 and generation 2
// using identical input/path/environment/target options. Generation 2 and
// generation 3 must be byte-identical.
func TestBootstrapSelfHost(t *testing.T) {
	target, ok := hostNativeTarget()
	if !ok {
		t.Skip("requires a supported native host")
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stage1 := filepath.Join(dir, "ql-stage1")
	stage2 := filepath.Join(dir, "ql-stage2")
	stage3 := filepath.Join(dir, "ql-stage3")
	// Generation 1 is produced by the Go bootstrap compiler (in-process).
	if err := cli([]string{"emit-exe", "compiler/cli_dump.qiu", "--target", target.String(), "-o", stage1}); err != nil {
		t.Fatalf("Go bootstrap compiler: %v", err)
	}
	if err := runBootstrapStage(root, stage1, target.String(), stage2); err != nil {
		t.Fatalf("generation 1: %v", err)
	}
	if err := runBootstrapStage(root, stage2, target.String(), stage3); err != nil {
		t.Fatalf("generation 2: %v", err)
	}
	second, err := os.ReadFile(stage2)
	if err != nil {
		t.Fatal(err)
	}
	third, err := os.ReadFile(stage3)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(second, third) {
		sum2 := sha256.Sum256(second)
		sum3 := sha256.Sum256(third)
		t.Fatalf("generation 2 and 3 differ: gen2=%d bytes %x gen3=%d bytes %x", len(second), sum2, len(third), sum3)
	}
	t.Logf("generation 2 == generation 3: %d bytes sha256=%x", len(second), sha256.Sum256(second))
}
