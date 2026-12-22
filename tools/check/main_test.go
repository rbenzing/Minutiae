package main

import (
	"slices"
	"strings"
	"testing"
)

// The FAST check uses Go's test cache; the RACE merge gate never does.
func TestFastTestStepsUseTheTestCache(t *testing.T) {
	steps := testStepsFor(false)
	if len(steps) == 0 {
		t.Fatal("no fast test steps")
	}
	for _, s := range steps {
		if slices.Contains(s.args, "-count=1") {
			t.Errorf("a fast test step disables the test cache: %v", s.args)
		}
		if len(s.args) < 2 || s.args[1] != "test" {
			t.Errorf("fast step is not a go test run: %v", s.args)
		}
	}
}

func TestRaceTestStepsAreUncached(t *testing.T) {
	t.Chdir("../..") // the prepare functions list packages relative to the module root
	steps := testStepsFor(true)
	if want := 3 + len(raceSoloTests); len(steps) != want {
		t.Fatalf("race gate has %d steps, want %d", len(steps), want)
	}
	for i, s := range steps {
		args := s.args
		if s.prepare != nil {
			var err error
			if args, err = s.prepare(); err != nil {
				t.Fatalf("step %d prepare: %v", i+1, err)
			}
		}
		if !slices.Contains(args, "-count=1") {
			t.Errorf("race-gate step %d runs tests with the cache enabled: %v", i+1, args)
		}
	}
}

// A test that alone takes most of the timeout under -race runs in a step of its own, never in the shared step, so
// a busy host cannot push the shared step past its timeout; every listed test still runs under -race exactly once.
func TestRaceSoloTestsRunInStepsOfTheirOwn(t *testing.T) {
	t.Chdir("../..")
	if len(raceSoloTests) == 0 {
		t.Fatal("no solo race tests")
	}
	steps := testStepsFor(true)
	if want := 3 + len(raceSoloTests); len(steps) != want {
		t.Fatalf("race gate has %d steps, want %d", len(steps), want)
	}
	runOf := func(i int) string {
		args, err := steps[i].prepare()
		if err != nil {
			t.Fatalf("step %d prepare: %v", i+1, err)
		}
		j := slices.Index(args, "-run")
		if j < 0 || j+1 >= len(args) {
			t.Fatalf("step %d has no -run: %v", i+1, args)
		}
		return args[j+1]
	}
	shared := runOf(2)
	for k, n := range raceSoloTests {
		if slices.Contains(raceConcurrencyTests, n) {
			t.Errorf("%s is in both race lists", n)
		}
		if strings.Contains(shared, n) {
			t.Errorf("the shared race step runs %s: %s", n, shared)
		}
		if got, want := runOf(3+k), "^("+n+")$"; got != want {
			t.Errorf("solo step %d runs %q, want %q", 4+k, got, want)
		}
	}
}
