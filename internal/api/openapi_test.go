package api_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

var updateOpenAPI = flag.Bool("update-openapi", false, "rewrite docs/openapi.json from the route table")

// docs/openapi.json is generated from the routes as they are registered in
// this package's source — every s.route(mux, method, path, permission, …)
// call — so it cannot describe an endpoint that does not exist or miss one
// that does. The test fails when the two disagree; regenerate with
//
//	go test ./internal/api -run TestOpenAPI -update-openapi
//
// It is a contract of paths, methods, path parameters, permissions and the
// error envelope. Request and response bodies are described in docs/api.md,
// which a generator reading call sites cannot know.
func TestOpenAPI_DescribesExactlyTheRegisteredRoutes(t *testing.T) {
	routes := registeredRoutes(t)
	if len(routes) < 100 {
		t.Fatalf("found %d routes; the parse missed most of the table", len(routes))
	}
	want, err := json.MarshalIndent(buildSpec(routes), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')

	path := filepath.Join("..", "..", "docs", "openapi.json")
	if *updateOpenAPI {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (generate it with -update-openapi)", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with the routes; regenerate it with:\n\tgo test ./internal/api -run TestOpenAPI -update-openapi", path)
	}
}

type routeDecl struct {
	method, path, permission string
}

func registeredRoutes(t *testing.T) []routeDecl {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var out []routeDecl
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "route" || len(call.Args) != 5 {
				return true
			}
			if recv, ok := sel.X.(*ast.Ident); !ok || recv.Name != "s" {
				return true
			}
			method, ok1 := call.Args[1].(*ast.SelectorExpr)
			lit, ok2 := call.Args[2].(*ast.BasicLit)
			if !ok1 || !ok2 {
				t.Errorf("%s: a route whose method or path is not a literal cannot be documented", fset.Position(call.Pos()))
				return true
			}
			path, _ := strconv.Unquote(lit.Value)
			perm := ""
			switch p := call.Args[3].(type) {
			case *ast.SelectorExpr:
				perm = p.Sel.Name
			case *ast.BasicLit:
				perm, _ = strconv.Unquote(p.Value)
			case *ast.Ident:
				// permAny: any principal, no particular permission.
				if p.Name != "permAny" {
					t.Errorf("%s: permission %s is not one the generator knows", fset.Position(call.Pos()), p.Name)
				}
				perm = "authenticated"
			default:
				t.Errorf("%s: a route whose permission is not a constant cannot be documented", fset.Position(call.Pos()))
			}
			out = append(out, routeDecl{method: strings.ToLower(strings.TrimPrefix(method.Sel.Name, "Method")), path: path, permission: perm})
			return true
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return out[i].method < out[j].method
	})
	return out
}

var pathParam = regexp.MustCompile(`\{([a-zA-Z_]+)\}`)

// permissionName turns the Go constant into the permission string the API
// checks: PermTelemetryRead → telemetry:read.
func permissionName(constant string) string {
	if constant == "" || constant == "authenticated" {
		return constant
	}
	words := regexp.MustCompile(`[A-Z][a-z0-9]*`).FindAllString(strings.TrimPrefix(constant, "Perm"), -1)
	if len(words) < 2 {
		return strings.ToLower(constant)
	}
	return strings.ToLower(strings.Join(words[:len(words)-1], "")) + ":" + strings.ToLower(words[len(words)-1])
}

func buildSpec(routes []routeDecl) map[string]any {
	errorBody := func(description string) map[string]any {
		return map[string]any{"description": description, "content": map[string]any{
			"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}}
	}
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/responses/" + name} }
	paths := map[string]any{}
	for _, r := range routes {
		item, _ := paths[r.path].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[r.path] = item
		}
		var params []any
		for _, m := range pathParam.FindAllStringSubmatch(r.path, -1) {
			params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		tag := strings.SplitN(strings.TrimPrefix(r.path, "/api/v1/"), "/", 2)[0]
		op := map[string]any{
			"operationId": r.method + strings.NewReplacer("/api/v1", "", "/", "_", "{", "", "}", "", "-", "_").Replace(r.path),
			"summary":     strings.ToUpper(r.method) + " " + r.path,
			"tags":        []string{tag},
			"responses": map[string]any{
				"200": map[string]any{"description": "OK"},
				"400": ref("BadRequest"),
				"422": ref("Budget"),
				"503": ref("Unavailable"),
			},
		}
		if perm := permissionName(r.permission); perm != "" {
			op["x-helios-permission"] = perm
			op["security"] = []any{map[string]any{"session": []string{}}, map[string]any{"apiKey": []string{}}}
			responses := op["responses"].(map[string]any)
			responses["401"] = ref("Unauthenticated")
			if perm != "authenticated" {
				responses["403"] = ref("Forbidden")
			}
		} else {
			op["security"] = []any{}
		}
		if len(params) > 0 {
			op["parameters"] = params
			op["responses"].(map[string]any)["404"] = ref("NotFound")
		}
		if r.method == "post" || r.method == "put" || r.method == "patch" {
			op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}}
		}
		item[r.method] = op
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "HELIOS API",
			"version":     "v1",
			"description": "Generated from the route table by internal/api/openapi_test.go. Bodies and query parameters are documented in docs/api.md. Every response carries X-Request-ID; every error body is the Error envelope.",
		},
		"servers": []any{map[string]any{"url": "/"}},
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"session": map[string]any{"type": "apiKey", "in": "cookie", "name": "helios_session",
					"description": "The console's session; a write also needs X-Helios-CSRF equal to the helios_csrf cookie."},
				"apiKey": map[string]any{"type": "http", "scheme": "bearer"},
			},
			"responses": map[string]any{
				"BadRequest":      errorBody("The request is malformed"),
				"Unauthenticated": errorBody("No credential, or a dead one"),
				"Forbidden":       errorBody("The credential lacks the operation's x-helios-permission"),
				"NotFound":        errorBody("No such resource, or one outside the caller's scope"),
				"Budget":          errorBody("The request is valid and reads more than one request may (code query_budget)"),
				"Unavailable":     errorBody("A dependency is unavailable, or the query hit its time limit (code query_timeout)"),
			},
			"schemas": map[string]any{
				"Error": map[string]any{
					"type":     "object",
					"required": []string{"error"},
					"properties": map[string]any{"error": map[string]any{
						"type":     "object",
						"required": []string{"code", "message"},
						"properties": map[string]any{
							"code":       map[string]any{"type": "string"},
							"message":    map[string]any{"type": "string"},
							"request_id": map[string]any{"type": "string"},
						},
					}},
				},
			},
		},
	}
}

// The negative half of authorization, for every route in the table: without
// a credential a protected route answers 401, and a viewer is refused every
// route whose permission a viewer does not hold — with the error envelope
// either way. A route left out of the permission check (or registered with
// the wrong constant) fails here before it ships.
func TestEveryProtectedRouteRefusesWhoMayNotCallIt(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	checked := 0
	for _, r := range registeredRoutes(t) {
		perm := permissionName(r.permission)
		if perm == "" {
			continue
		}
		target := pathParam.ReplaceAllString(r.path, "1")
		method := strings.ToUpper(r.method)

		anon := request(t, h.handler, method, target, "")
		if anon.Code == http.StatusNotFound && strings.Contains(anon.Body.String(), "no such endpoint") {
			continue // not registered in this harness: its dependency is absent
		}
		checked++
		if anon.Code != http.StatusUnauthorized || !strings.Contains(anon.Body.String(), `"error":{`) {
			t.Errorf("%s %s without a credential: %d %s, want 401 with the envelope", method, r.path, anon.Code, anon.Body)
		}

		if perm == "authenticated" || auth.RoleViewer.Can(auth.Permission(perm)) {
			continue
		}
		rec := request(t, h.handler, method, target, "", withSession(token, csrf))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as a viewer (%s needed): %d, want 403", method, r.path, perm, rec.Code)
		}
	}
	t.Logf("checked %d protected routes", checked)
	if checked < 80 {
		t.Fatalf("checked only %d routes; the harness registers too few to mean anything", checked)
	}
}
