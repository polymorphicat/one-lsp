package deps

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSourcePlan(t *testing.T) {
	root := isolated(t)
	r := localRepository()
	groups := []string{"org.jetbrains.kotlin", "org.springframework", "com.google.code.gson", "demo"}
	const kt = "org.jetbrains.kotlin:kotlin-test:2.2.21"
	const kt5 = "org.jetbrains.kotlin:kotlin-test-junit5:2.2.21"
	const spring = "org.springframework:spring-web:7.1.0"
	missing := []string{kt, kt5, spring, "internal.private:api:1"}
	for _, tc := range []struct {
		path, want string
	}{
		{"kotlin.test.Test", kt5},
		{"kotlin.test.assertEquals", kt},
		{"org.springframework.web.bind.annotation.GetMapping", spring},
		{"org.springframework.webflux.Other", ""},
		{"internal.private.App", ""},
		{"kotlin.text.StringBuilder", ""},
		{"com.google.gson.Gson", ""},
	} {
		got, ok := PlanSource("", tc.path, missing, groups)
		if ok != (tc.want != "") || ok && (!got.NeedsBinary() || got.String() != tc.want) {
			t.Errorf("%s: %v %v", tc.path, got, ok)
		}
	}
	for _, bad := range [][]string{
		{"demo:a:1", "demo:b:2"}, {"demo:a:1", "demo:a:2"}, {"demo:a:1-SNAPSHOT"},
		{"demo:a:1.+"}, {"demo:a:RELEASE"}, {"demo:a:latest"}, {"demo:a:../1"}, {"demo:a:"},
	} {
		if _, ok := PlanSource("", "demo.App", bad, groups); ok {
			t.Error("ambiguous or dynamic", bad)
		}
	}
	local := write(t, root, "libs/gson-1.jar", "")
	private := write(t, r.m2, "internal/private/gson/1/gson-1.jar", "")
	for _, p := range []string{local, private} {
		if _, ok := PlanSource(p, "kotlin.test.Test", missing, groups); ok {
			t.Error("an unapproved binary must never fall back to a guessed coordinate", p)
		}
	}
	jar := write(t, r.gradle, "com.google.code.gson/gson/2.11.0/hash/gson-2.11.0.jar", "")
	if a, ok := PlanSource(jar, "com.google.gson.Gson", missing, groups); !ok || a.NeedsBinary() || a.String() != "com.google.code.gson:gson:2.11.0" {
		t.Fatal("did not select exact version", a)
	}
	if _, ok := PlanSource(jar, "com.google.gson.Gson", nil, []string{"com.google"}); ok {
		t.Fatal("group prefix matched")
	}
	write(t, r.cache, "com/google/code/gson/gson/2.11.0/gson-2.11.0-sources.jar", "")
	if _, ok := PlanSource(jar, "com.google.gson.Gson", nil, groups); ok {
		t.Fatal("unnecessary fetch")
	}
}

func TestFetchOnlyMissingClassifiers(t *testing.T) {
	for _, withJAR := range []bool{true, false} {
		isolated(t)
		r := localRepository()
		path := ""
		want := []string{central + "demo/lib/1/lib-1-sources.jar"}
		if withJAR {
			path = write(t, r.m2, "demo/lib/1/lib-1.jar", "local")
		} else {
			want = append([]string{central + "demo/lib/1/lib-1.jar"}, want...)
		}
		a, ok := PlanSource(path, "demo.Entry", []string{"demo:lib:1"}, []string{"demo"})
		if !ok {
			t.Fatal("expected request")
		}
		var calls []string
		r.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.URL.String())
			h := http.Header{}
			h.Set("X-Checksum-Sha1", fmt.Sprintf("%x", sha1.Sum([]byte("artifact"))))
			return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader("artifact"))}, nil
		})
		if err := a.fetch(context.Background(), r); err != nil || !slices.Equal(calls, want) {
			t.Fatal(err, calls)
		}
		warm := localRepository()
		warm.client = r.client
		if err := a.fetch(context.Background(), warm); err != nil || !slices.Equal(calls, want) {
			t.Fatal("warm cache", err)
		}
		if _, err := os.Stat(filepath.Join(r.cache, "demo/lib/1/lib-1-sources.jar")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSourceDownloadFailure(t *testing.T) {
	for _, status := range []int{200, 404, 429, 0} {
		isolated(t)
		r := localRepository()
		path := write(t, r.m2, "demo/lib/1/lib-1.jar", "local")
		a, _ := PlanSource(path, "demo.Entry", nil, []string{"demo"})
		ctx, cancel := context.WithCancel(context.Background())
		r.client.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
			if status == 0 {
				cancel()
				return nil, req.Context().Err()
			}
			h := http.Header{}
			h.Set("X-Checksum-Sha1", "wrong")
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader("bad"))}, nil
		})
		err := a.fetch(ctx, r)
		cancel()
		if err == nil || (status == 429) != errors.Is(err, ErrRateLimited) || (status == 0) != errors.Is(err, context.Canceled) {
			t.Fatal(status, err)
		}
		if SourceArchive(path) != "" || len(entries(filepath.Join(r.cache, "demo/lib/1"))) != 0 {
			t.Fatal("invalid or partial source published")
		}
	}
}
