package user

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// The business logic does not know HTTP, SQL nor how other services are called.
func TestLayers(t *testing.T) {
	for _, file := range []string{"user.go", "service.go", "link.go", "profile.go", "events.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			for _, forbidden := range []string{"go-utils/web", "go-utils/postgres", "go-utils/httpclient", "pgx", "internal/client", "internal/app"} {
				if strings.Contains(imp.Path.Value, forbidden) {
					t.Errorf("%s imports %s", file, imp.Path.Value)
				}
			}
		}
	}
}
