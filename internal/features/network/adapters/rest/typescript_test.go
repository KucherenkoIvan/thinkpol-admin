package rest

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

var write = flag.Bool("write", false, "write the page's types instead of comparing them (make types)")

// TestPageTypes keeps the page's types equal to the JSON this package speaks.
func TestPageTypes(t *testing.T) {
	const file = "../../../../../ui/src/api.gen.ts"
	want := "// Written by `make types` from the Go types. Don't edit.\n"
	for _, v := range []any{
		domain.View{}, domain.Alarm{}, domain.NodeView{}, domain.Setting{}, domain.LinkView{}, domain.TransportView{},
		domain.TalkView{}, domain.Route{}, domain.Exit{}, domain.Change{}, domain.Word{}, domain.MapSummary{}, domain.Pull{},
		domain.Samples{}, example.Scene{}, ActionRequest{}, PlaceRequest{}, ActionResponse{},
	} {
		want += typescript(t, reflect.TypeOf(v))
	}
	if *write {
		if err := os.WriteFile(file, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s differs from the Go types: run make types", file)
	}
}

func typescript(t *testing.T, s reflect.Type) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nexport type %s = {\n", s.Name())
	for i := range s.NumField() {
		f := s.Field(i)
		if !f.IsExported() {
			continue
		}
		fmt.Fprintf(&b, "  %s: %s\n", f.Tag.Get("json"), fieldType(t, f.Type))
	}
	return b.String() + "}\n"
}

func fieldType(t *testing.T, f reflect.Type) string {
	switch f.Kind() {
	case reflect.Pointer:
		return fieldType(t, f.Elem())
	case reflect.Slice:
		return fieldType(t, f.Elem()) + "[]"
	case reflect.Struct:
		return f.Name()
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Float64, reflect.Int, reflect.Int64:
		return "number"
	}
	t.Fatalf("no TypeScript type for %s yet", f)
	return ""
}
