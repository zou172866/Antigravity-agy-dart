package outline

import (
	"strings"
	"testing"

	"agy-dart/internal/utf8cap"
)

func TestNewLanguagesOutline(t *testing.T) {
	cases := []struct {
		name     string
		relPath  string
		src      string
		contains []string
	}{
		{
			name:    "sql",
			relPath: "db/schema.sql",
			src: `CREATE TABLE public.users (
  id BIGINT PRIMARY KEY,
  email TEXT NOT NULL
);

CREATE OR REPLACE FUNCTION public.get_user(uid BIGINT) RETURNS TEXT AS $$
BEGIN
  RETURN 'ok';
END;
$$ LANGUAGE plpgsql;

CREATE INDEX idx_users_email ON public.users(email);
CREATE TABLE /* ` + strings.Repeat("说明", 80) + ` */ "中文数据表" (id INT);
`,
			contains: []string{"users", "get_user", "idx_users_email", "中文数据表"},
		},
		{
			name:    "proto",
			relPath: "api/service.proto",
			src: `syntax = "proto3";
package api.v1;

service UserService {
  rpc GetUser(GetUserRequest) returns (User);
}

message GetUserRequest {
  string id = 1;
}

enum Status {
  STATUS_UNSPECIFIED = 0;
}
`,
			contains: []string{"UserService", "GetUser", "GetUserRequest", "Status"},
		},
		{
			name:    "graphql",
			relPath: "schema.graphql",
			src: `type User {
  id: ID!
  name: String!
}

input CreateUserInput {
  name: String!
}

query GetUser($id: ID!) {
  user(id: $id) {
    id
  }
}
`,
			contains: []string{"User", "CreateUserInput", "GetUser"},
		},
		{
			name:    "terraform",
			relPath: "infra/main.tf",
			src: `terraform {
  required_version = ">= 1.5.0"
}

resource "aws_s3_bucket" "assets" {
  bucket = "my-assets"
}

variable "region" {
  default = "us-east-1"
}

output "bucket_arn" {
  value = aws_s3_bucket.assets.arn
}
`,
			contains: []string{"aws_s3_bucket.assets", "region", "bucket_arn"},
		},
		{
			name:    "dockerfile",
			relPath: "docker/Dockerfile.prod",
			src: `FROM golang:1.22 AS builder
WORKDIR /src
RUN go build -o /out/app ./cmd/app

FROM alpine:3.20 AS runtime
COPY --from=builder /out/app /usr/local/bin/app
ENTRYPOINT ["/usr/local/bin/app"]
`,
			contains: []string{"builder", "runtime"},
		},
		{
			name:    "containerfile",
			relPath: "Containerfile",
			src: `FROM debian:bookworm
RUN apt-get update
CMD ["bash"]
`,
			contains: []string{"stage debian:bookworm", "cmd [\"bash\"]"},
		},
		{
			name:    "shell",
			relPath: "scripts/deploy.sh",
			src: `#!/usr/bin/env bash
set -euo pipefail

function build_release() {
  echo "building"
}

verify_health() {
  return 0
}
`,
			contains: []string{"build_release", "verify_health"},
		},
		{
			name:    "css_and_scss",
			relPath: "styles/theme.scss",
			src: `/* === Layout Tokens === */
:root {
  --accent: #09f;
}

@mixin flex-center($dir: row) {
  display: flex;
  flex-direction: $dir;
}

.banner { background: url(https://example.com/bg.png); }

@media (min-width: 768px) {
  .container {
    width: 720px;
  }
}

.card-primary {
  display: grid;
}
`,
			contains: []string{"Layout Tokens", ":root", "@mixin flex-center($dir: row)", "(min-width: 768px)"},
		},
		{
			name:    "html",
			relPath: "web/index.html",
			src: `<!doctype html>
<html>
  <head><title>App</title></head>
  <body>
    <header id="top-bar">Nav</header>
    <main id="content">
      <section id="hero">Hero</section>
    </main>
  </body>
</html>
`,
			contains: []string{"<header #top-bar>", "<main #content>"},
		},
		{
			name:    "vue_sfc",
			relPath: "src/UserPanel.vue",
			src: `<template>
  <main id="panel-root">
    <section id="details">Hi</section>
  </main>
</template>
<script setup lang="ts">
export function loadUser(id: string) {
  return id
}
</script>
`,
			contains: []string{"<template>", "<script setup lang=\"ts\">"},
		},
		{
			name:    "svelte_and_astro",
			relPath: "src/Card.svelte",
			src: `<script lang="ts">
export let title: string = "hi";
</script>
<section id="card-box">
  <p>{title}</p>
</section>
`,
			contains: []string{"<script lang=\"ts\">", "<section #card-box>"},
		},
		{
			name:    "astro",
			relPath: "src/pages/index.astro",
			src: `---
const greeting = "hello";
function formatTitle(s: string) { return s; }
---
<main id="astro-main">
  <h1>{greeting}</h1>
</main>
`,
			contains: []string{"frontmatter ---", "formatTitle", "<main #astro-main>"},
		},
		{
			name:    "swift",
			relPath: "Sources/App/UserStore.swift",
			src: `public protocol StoreProtocol {
    func fetch(id: String) async throws -> String
}

public final class UserStore: StoreProtocol {
    public func fetch(id: String) async throws -> String {
        return id
    }
}
`,
			contains: []string{"StoreProtocol", "UserStore", "fetch"},
		},
		{
			name:    "objc",
			relPath: "App.mm",
			src: `@implementation App
- (void)load:(NSString *)key
      options:(NSDictionary *)opts {
    [self fetch:key]; // /*
}
@end
int helper() { return 1; }
`,
			contains: []string{"L1-6 implementation App", "L2-5 method load:options:", "L7 function helper"},
		},
		{
			name:    "lua",
			relPath: "src/tools.lua",
			src: `-- function fake() end
local function run(xs)
  for _, x in ipairs(xs) do
    if x then print("end") end -- end
  end
end
function M:tick() end
M.emit = function() return [=[ end ]=] end
`,
			contains: []string{"L2-6 function run", "L7 function M:tick", "L8 function M.emit"},
		},
		{
			name:     "makefile",
			relPath:  "build/Makefile",
			src:      "GO := go\n.PHONY: test lint\ntest: build\n\t$(GO) test ./...\nlint::\n\t$(GO) vet ./...\n",
			contains: []string{"L3-4 target test", "L5-6 target lint"},
		},
		{
			name:    "dart_and_diff_intact",
			relPath: "lib/widget.dart",
			src: `class CounterWidget {
  int value = 0;
  void increment() {
    value++;
  }
}
`,
			contains: []string{"CounterWidget", "increment"},
		},
		{
			name:    "patch_diff_intact",
			relPath: "changes.patch",
			src: `--- a/foo.txt
+++ b/foo.txt
@@ -1,2 +1,2 @@
-old
+new
`,
			contains: []string{"foo.txt"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			syms := Symbols(tc.relPath, []byte(tc.src), 2)
			if len(syms) == 0 {
				t.Fatalf("Symbols(%s) returned 0 symbols", tc.relPath)
			}
			lineCount := len(strings.Split(strings.TrimSuffix(tc.src, "\n"), "\n"))
			out := Render(tc.relPath, lineCount, syms, utf8cap.Budget(8000))
			for _, want := range tc.contains {
				if !strings.Contains(out, want) {
					t.Fatalf("Render(%s) missing %q in:\n%s", tc.relPath, want, out)
				}
			}
		})
	}
}

func TestPythonDecoratorMetadata(t *testing.T) {
	src := `from dataclasses import dataclass
import pytest

@dataclass
class UserRecord:
    id: int

    @router.post("/sync")
    def sync_now(self):
        return True

@app.route("/health", methods=["GET", "HEAD"])
def health():
    return "ok"

@router.get(
    "/items/{item_id}"
)
async def get_item(item_id: str):
    return item_id

@pytest.fixture
def sample_user():
    return UserRecord(1)

@app.route(
    "/items/a,b#frag(1)",
    summary="say \"hi), # not comment\"",
    methods=["GET", "POST"],
)
def quoted_route():
    return "ok"

@app.route(
    description="""line 1 ) # inside triple
still inside, \"\"\" escaped, (parens)""",
    note='it\'s ), # fine',
    path="/multiline",
    methods=["PUT", "PATCH"], # trailing comment with ) and "
)
def multiline_quoted_route():
    return "updated"

@registry["""key ) #
second line"""]
@router.delete("/after-skip")
def after_skipped_decorator():
    return True
`
	syms := Symbols("app/routes.py", []byte(src), 2)
	lineCount := len(strings.Split(strings.TrimSuffix(src, "\n"), "\n"))
	out := Render("app/routes.py", lineCount, syms, utf8cap.Budget(8000))
	wants := []string{
		"(@dataclass)",
		"(route POST /sync)",
		"(route GET|HEAD /health)",
		"(route GET /items/{item_id})",
		"(@pytest.fixture)",
		"(route GET|POST /items/a,b#frag(1))",
		"(route PUT|PATCH /multiline)",
		"(route DELETE /after-skip)",
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("expected Python decorator detail %q in:\n%s", want, out)
		}
	}
}

func TestRenderSkeletonWithEncoding(t *testing.T) {
	pySrc := `from dataclasses import dataclass

@dataclass
class Service:
    """Service docs."""
    name: str

    def run(self, count: int) -> bool:
        x = count + 1
        y = x * 2
        return y > 0
`
	syms := Symbols("pkg/service.py", []byte(pySrc), 2)
	skel := RenderSkeletonWithEncoding("pkg/service.py", "utf-8", []byte(pySrc), syms, utf8cap.Budget(8000))
	if !strings.Contains(skel, "Skeleton: pkg/service.py") {
		t.Fatalf("missing Skeleton header:\n%s", skel)
	}
	if !strings.Contains(skel, "@dataclass") || !strings.Contains(skel, "name: str") || !strings.Contains(skel, "def run(self, count: int) -> bool:") {
		t.Fatalf("expected signature/decorator/dataclass field preserved in skeleton:\n%s", skel)
	}
	if strings.Contains(skel, "y = x * 2") {
		t.Fatalf("expected body collapsed in skeleton mode:\n%s", skel)
	}

	dcOnlySrc := `from dataclasses import dataclass

@dataclass
class Config:
    host: str
    port: int = 8080
`
	dcSyms := Symbols("pkg/config.py", []byte(dcOnlySrc), 2)
	dcSkel := RenderSkeleton("pkg/config.py", []byte(dcOnlySrc), dcSyms, utf8cap.Budget(8000))
	if !strings.Contains(dcSkel, "host: str") || !strings.Contains(dcSkel, "port: int = 8080") {
		t.Fatalf("expected pure-field dataclass fields preserved in skeleton:\n%s", dcSkel)
	}

	goSrc := `package demo

import "fmt"

// Greet returns a greeting.
func Greet(name string) string {
	msg := fmt.Sprintf("hi %s", name)
	return msg
}
`
	goSyms := Symbols("demo/greet.go", []byte(goSrc), 2)
	goSkel := RenderSkeleton("demo/greet.go", []byte(goSrc), goSyms, utf8cap.Budget(8000))
	if !strings.Contains(goSkel, "func Greet(name string) string") || strings.Contains(goSkel, `fmt.Sprintf("hi %s"`) {
		t.Fatalf("unexpected Go skeleton output:\n%s", goSkel)
	}
}
