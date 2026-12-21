package apitypes

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forge-pages/forge-pages/libs/wire"
)

// jsonFields lists a struct's JSON keys, including those of embedded structs.
func jsonFields(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case name == "-" || !f.IsExported():
		case f.Anonymous && name == "":
			out = append(out, jsonFields(f.Type)...)
		case name == "":
			out = append(out, f.Name)
		default:
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// The structs written by hand for their domain helpers must encode exactly the fields of the
// OpenAPI schema (ADR-0015): a field added on one side only fails here.
func TestHandwrittenTypesMatchTheContract(t *testing.T) {
	for _, pair := range [][2]any{
		{PreviewAccess{}, wire.PreviewAccess{}},
		{ProjectAccess{}, wire.ProjectAccess{}},
		{ProjectWriteResult{}, wire.ProjectWriteResult{}},
		{Identity{}, wire.Identity{}},
		{Me{}, wire.Me{}},
		{User{}, wire.User{}},
		{DeployRequest{}, wire.DeployRequest{}},
		{DeployEvent{}, wire.DeployEvent{}},
		{Namespace{}, wire.Namespace{}},
		{Project{}, wire.Project{}},
		{Deployment{}, wire.Deployment{}},
		{RollbackResult{}, wire.RollbackResult{}},
		{Preview{}, wire.Preview{}},
		{ProjectToken{}, wire.ProjectToken{}},
		{ErrorResponse{}, wire.ErrorResponse{}},
	} {
		hand, gen := reflect.TypeOf(pair[0]), reflect.TypeOf(pair[1])
		if got, want := jsonFields(hand), jsonFields(gen); !slices.Equal(got, want) {
			t.Errorf("%s encodes %v, the contract has %v", hand.Name(), got, want)
		}
	}
}
