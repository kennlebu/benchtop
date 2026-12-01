package main

import (
	"reflect"
	"testing"
)

func TestReorderKeepsFlagValues(t *testing.T) {
	got := reorder([]string{"api.test", "--proxy", ":3000", "--https"})
	want := []string{"--proxy", ":3000", "--https", "api.test"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reorder = %v, want %v", got, want)
	}
	got = reorder([]string{"start", "--tld", "test,dev"})
	want = []string{"--tld", "test,dev", "start"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reorder = %v, want %v", got, want)
	}
}
