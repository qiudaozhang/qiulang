package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const types = `class P {int x;} class Pair {P a;P b;}
void edit(mut P p){p.x=9;}
void both(mut P a,P b){}
void other(P a,mut P b){}
int inc(mut P p){p.x=p.x+1;return p.x;}
void nested(P a,int b){}
void arrays(int[] a,mut int[] b){}
`

func TestBorrowErrors(t *testing.T) {
	for _, tc := range []struct{ body, msg string }{
		{"void bad(P p){p.x=1;}", "只读"},
		{"void bad(P p){p=P(3);}", "只读"},
		{"void bad(Pair p){edit(p.a);}", "可写"},
		{"void bad(int[] a){a[0]=3;}", "只读"},
		{"void bad(mut int i){}", "mut"},
		{"void bad(P p){edit(p);}", "可写"},
		{"void bad(P p){both(p,p);}", "可写"},
		{"void dual(mut P a,mut P b){}void bad(mut P p){dual(p,p);}", "冲突"},
		{"void readAfter(mut P a,int i){}void bad(mut P p){readAfter(p,p.x);}", "冲突"},
		{"void bad(mut P p){both(p,p);}", "冲突"},
		{"void bad(mut P p){other(p,p);}", "冲突"},
		{"void bad(mut Pair p){both(p.a,p.b);}", "冲突"},
		{"void bad(mut Pair p){nested(p.a,inc(p.b));}", "冲突"},
		{"void bad(){int[] a={1};arrays(a,a);}", "冲突"},
		{"void bad(){edit(P(1));}", "可写"},
		{"void bad(){shared P p=P(1);edit(p);}", "可写"},
		{"void bad(){shared Pair p=Pair(P(1),P(2));p.a.x=3;}", "只读"},
		{"void bad(){shared P p=P(1);p=P(2);}", "只读"},
		{"void bad(){int[] a=new int[2];a=a;}", "整体赋值"},
		{"P bad(){int[] a=new int[2];return a;}", "需要 P"},
		{"void bad(){shared int a=2;}", "只支持"},
		{"class Bad {shared P p;}", "需要"},
	} {
		_, err := compile("bad.qiu", types+tc.body+" void main(){}")
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: got %v, want %s", tc.body, err, tc.msg)
		}
	}
}

func TestMemory(t *testing.T) {
	for _, tc := range []struct {
		name, src, out string
		alloc, retain  int
		failure        string
	}{
		{"library", `import std.arrays;
 void main(){int[] a=new int[5];fill(a,2);a[1]=7;reverse(a);println(indexOf(a,7));println(sum(a));
 int[] b=new int[0];fill(b,3);reverse(b);println(indexOf(b,0));println(sum(b));}`, "3\n15\n-1\n0\n", 1, 0, ""},
		{"sumOverflow", `import std.arrays;
 void main(){int[] a=new int[2];a[0]=9223372036854775807;a[1]=1;println(sum(a));}`, "", 1, 0, "integer overflow"},
		{"loans", `void forward(mut P p){edit(p);}
 int sum(P a,P b){return a.x+b.x;}
 void main(){P p=P(2);println(sum(p,p));println(p.x+inc(p));forward(p);println(p.x);}`, "4\n5\n9\n", 0, 0, ""},
		{"shared", `P snapshot(P p){shared P a=p;if(true){shared P b=(a);return b;}return p;}
 void main(){P p=P(3);shared P s=snapshot(p);P copy=s;edit(copy);println(s.x);println(copy.x);}`, "3\n9\n", 2, 1, ""},
		{"repeat", `void roundtrip(int i){shared P x=P(i);int[] a=new int[32];
 if(i%2==0){shared P y=x;int[] b=new int[1];b[0]=y.x;return;}
 a[0]=x.x;}
 void main(){int i=0;while(i<10000){int[] v=new int[1];roundtrip(i);i=i+1;}println(i);}`, "10000\n", 35000, 5000, ""},
		{"slices", `void set(mut int[] x){x[0]=x[0]+1;}
 int read(int[] v){return v[0];}
 void main(){int[] x=new int[2];int[] y={8};set(x);set(y);println(read(x));println(y[0]);int[] z=new int[0];println(z.length);}`, "1\n9\n0\n", 1, 0, ""},
		{"recursive", `int recurse(int n){int[] a=new int[1];a[0]=n;if(n==0){return 0;}return a[0]+recurse(n-1);}
 void main(){println(recurse(100));}`, "5050\n", 101, 0, ""},
		{"bounds", `void bad(int[] a){shared P p=P(5);shared P alias=p;println(a[a.length]);}
 void main(){int[] a=new int[1];bad(a);}`, "", 2, 1, "array index out of bounds"},
		{"oomArray", `void inner(){shared P p=P(1);shared P q=p;int[] a=new int[16];}
 void main(){int[] outer=new int[1];inner();}`, "", 2, 1, "out of memory"},
		{"oomBox", `void main(){shared P x=P(0);shared P y=x;int[] a=new int[1];shared P z=P(3);}`, "", 2, 1, "out of memory"},
		{"negative", `void main(){shared P p=P(1);int[] a=new int[-1];}`, "", 1, 0, "negative array length"},
		{"overflow", `void main(){int[] a=new int[9223372036854775807];}`, "", 0, 0, "array too large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src
			if !strings.HasPrefix(src, "import ") {
				src = types + src
			}
			c, err := compile("mem.qiu", src)
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(t.TempDir(), "test")
			args := []string{"-std=c11", "-O2", "-DQIU_MEMORY_TEST", "-x", "c", "-", "-o", bin}
			switch tc.name {
			case "repeat":
				args = append(args, "-DQIU_EXPECT_PEAK=4")
			case "oomArray", "oomBox":
				args = append(args, "-DQIU_FAIL_AFTER=2", "-DQIU_EXPECT_PEAK=2")
			}
			if os.Getenv("QIU_SANITIZE") == "1" {
				args = append(args, "-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-fno-omit-frame-pointer")
			}
			cc := os.Getenv("CC")
			if cc == "" {
				cc = "cc"
			}
			cmd := exec.Command(cc, args...)
			cmd.Stdin = strings.NewReader(c)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			cmd = exec.Command(bin)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if cmd.ProcessState == nil {
				t.Fatal(err)
			}
			counts := fmt.Sprintf("allocations=%d retains=%d live=0\n", tc.alloc, tc.retain)
			if string(out) != tc.out || !strings.HasPrefix(stderr.String(), counts) || (tc.failure == "" && (err != nil || stderr.String() != counts)) || (tc.failure != "" && (cmd.ProcessState.ExitCode() != 1 || !strings.HasSuffix(stderr.String(), ": "+tc.failure+"\n"))) {
				t.Fatalf("stdout=%q stderr=%q error=%v expected %s", out, stderr.String(), err, counts)
			}
		})
	}
}

func TestLibraryChecks(t *testing.T) {
	for _, src := range []string{
		"import std.missing;void main(){}",
		"import std.arrays;import std.arrays;void main(){}",
		"import std.arrays;void bad(int[] a){reverse(a);}void main(){}",
		"void main(){int[] a={1};println(sum(a));}",
		"import std.arrays;void main(){}void sum(){}",
	} {
		if _, err := compile("lib.qiu", src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
