package jvm

import (
	"slices"
	"strings"
	"testing"
)

func TestSpringRoutes(t *testing.T) {
	const java = `package demo;
import org.springframework.web.bind.annotation.*;
@RestController
@RequestMapping(path={"/api","/legacy"})
class Api {
  @GetMapping String list(){ return "OK"; }
  @RequestMapping(method={RequestMethod.POST, RequestMethod.PUT}, value="/create")
  void save(){}
  @GetMapping(PATH) void dynamic(){}
  void unannotated(){}
}`
	const kt = `package demo
import org.springframework.stereotype.Controller
import org.springframework.web.bind.annotation.*
private const val VIEW = "home"
@Controller
@RequestMapping("/v1")
class Web {
    @GetMapping(path=["/users", "/people"])
    fun users() = VIEW
}
`
	idx := workspace(t, map[string]string{userURI: kt, serviceURI: java})
	want := []string{"GET /api", "GET /legacy", "POST /api/create", "PUT /api/create", "POST /legacy/create", "PUT /legacy/create", "GET /v1/users", "GET /v1/people"}
	var got []string
	for _, item := range idx.Symbols("", "/") {
		got = append(got, item.Name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("routes %v, want %v", got, want)
	}
	if h := idx.Hover(userURI, pos(t, kt, "fun |users")); h == nil || !strings.Contains(h.Contents, "GET /v1/users") {
		t.Fatalf("hover: %+v", h)
	}
	if err := idx.Update(userURI, []byte(strings.Replace(kt, "/v1", "/v2", 1))); err != nil {
		t.Fatal(err)
	}
	if len(idx.Symbols("", "/v1")) != 0 || len(idx.Symbols("", "/v2")) != 2 {
		t.Fatal("stale routes after edit")
	}
}

func TestSpringInjection(t *testing.T) {
	const java = `package demo;
import org.springframework.stereotype.Service;
import org.springframework.context.annotation.Primary;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.web.bind.annotation.*;
interface Msg {}
@Primary @Service("blue") class Blue implements Msg {}
@Service("red") class Red implements Msg {}
@RestController class Web {
  private final Msg svc;
  Web(@Qualifier("red") Msg value){ this.svc=value; }
  @PostMapping("/updates") void post(@RequestBody Msg payload){}
}
`
	const kt = `package demo
import org.springframework.context.annotation.*
import org.springframework.beans.factory.annotation.Qualifier
import org.springframework.stereotype.Service
@Service
class Client(val defaultMsg: Msg)
@Configuration
class Config {
    @Bean("example")
    fun factory(@Qualifier("red") msg: Msg) = Client(msg)
}
`
	idx := workspace(t, map[string]string{serviceURI: java, userURI: kt})
	for _, tt := range []struct{ uri, src, from, to string }{
		{serviceURI, java, "Msg |svc", "Red"},
		{serviceURI, java, "Msg |value", "Red"},
		{serviceURI, java, "this.|svc", "Red"},
		{userURI, kt, "val |defaultMsg", "Blue"},
		{userURI, kt, ") |msg: Msg", "Red"},
	} {
		got := idx.Implementations(tt.uri, pos(t, tt.src, tt.from))
		if len(got) != 1 || got[0].URI != serviceURI || got[0].Range.Start != pos(t, java, "class |"+tt.to) {
			t.Errorf("injection %s: %+v", tt.from, got)
		}
	}
	if got := idx.Implementations(serviceURI, pos(t, java, "Msg |payload")); len(got) != 0 {
		t.Errorf("request body identified as bean: %+v", got)
	}
	if len(idx.Symbols("", "Bean example")) != 1 {
		t.Fatal("missing @Bean method")
	}
}

func TestUnrelatedAnnotations(t *testing.T) {
	const src = `import example.RestController;
import example.GetMapping;
@RestController class Test {
 @GetMapping("/not-spring") void test(){}
}`
	idx := workspace(t, map[string]string{serviceURI: src})
	if len(idx.Symbols("", "/not-spring")) > 0 || len(idx.Symbols("", "Bean ")) > 0 {
		t.Fatal("found Spring components in unrelated framework")
	}
}
