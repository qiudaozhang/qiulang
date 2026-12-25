package main

import (
	"errors"
	"fmt"
	"runtime"
)

// nativeTarget names one supported native backend target. The target is
// independent of the host running ql so emit-obj/emit-exe can cross-compile.
type nativeTarget struct {
	GOOS   string
	GOARCH string
}

func (t nativeTarget) String() string { return t.GOOS + "/" + t.GOARCH }

var (
	targetDarwinArm64 = nativeTarget{GOOS: "darwin", GOARCH: "arm64"}
	targetLinuxARM64  = nativeTarget{GOOS: "linux", GOARCH: "arm64"}
	targetLinuxAMD64  = nativeTarget{GOOS: "linux", GOARCH: "amd64"}
)

func parseNativeTarget(name string) (nativeTarget, error) {
	switch name {
	case targetDarwinArm64.String():
		return targetDarwinArm64, nil
	case targetLinuxARM64.String():
		return targetLinuxARM64, nil
	case targetLinuxAMD64.String():
		return targetLinuxAMD64, nil
	default:
		return nativeTarget{}, fmt.Errorf("不支持的原生目标 %q", name)
	}
}

// hostNativeTarget reports the native target matching the current host, if
// the native backend can run there.
func hostNativeTarget() (nativeTarget, bool) {
	target, err := parseNativeTarget(runtime.GOOS + "/" + runtime.GOARCH)
	return target, err == nil
}

// defaultOutputTarget picks the default target for emit-obj/emit-exe. Known
// hosts use their own target; other hosts keep the historical macOS arm64
// cross-output default.
func defaultOutputTarget() nativeTarget {
	if target, ok := hostNativeTarget(); ok {
		return target
	}
	return targetDarwinArm64
}

// nativeUnsupportedError marks an input feature that a selected native
// backend does not implement. It is separate from malformed input so the
// Linux build path can retain its C transition fallback for future target
// gaps while explicit emit commands report the missing feature clearly.
type nativeUnsupportedError struct {
	msg string
}

func (e *nativeUnsupportedError) Error() string { return e.msg }

func nativeUnsupportedf(format string, args ...any) error {
	return &nativeUnsupportedError{msg: fmt.Sprintf(format, args...)}
}

func isNativeUnsupported(err error) bool {
	var unsupported *nativeUnsupportedError
	return errors.As(err, &unsupported)
}

// ObjectForTarget emits a native object for the named GOOS/GOARCH target.
func (p *CheckedProgram) ObjectForTarget(target string) ([]byte, error) {
	t, err := parseNativeTarget(target)
	if err != nil {
		return nil, err
	}
	switch t {
	case targetDarwinArm64:
		return p.Object()
	case targetLinuxARM64:
		return p.linuxARM64ELF(true)
	case targetLinuxAMD64:
		image, err := p.amd64Image()
		if err != nil {
			return nil, err
		}
		return image.object()
	default:
		return nil, fmt.Errorf("不支持的原生目标 %q", target)
	}
}

// ExecutableForTarget emits a native executable for the named GOOS/GOARCH
// target without invoking an assembler, linker or C compiler.
func (p *CheckedProgram) ExecutableForTarget(target string) ([]byte, error) {
	t, err := parseNativeTarget(target)
	if err != nil {
		return nil, err
	}
	switch t {
	case targetDarwinArm64:
		return p.Executable()
	case targetLinuxARM64:
		return p.linuxARM64ELF(false)
	case targetLinuxAMD64:
		image, err := p.amd64Image()
		if err != nil {
			return nil, err
		}
		return image.executable()
	default:
		return nil, fmt.Errorf("不支持的原生目标 %q", target)
	}
}
