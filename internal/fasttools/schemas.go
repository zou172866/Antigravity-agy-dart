package fasttools

import (
	"encoding/json"

	"agy-dart/internal/mcp"
)

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return json.RawMessage(b)
}

func batchSearchSchema() mcp.Schema {
	compactProps := map[string]any{
		"cwd": map[string]any{"type": "string"},
		"queries": map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": 20,
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":          map[string]any{"type": "string", "enum": []string{"text", "regex", "glob", "fuzzy", "git", "symbol", "related"}},
					"pattern":       map[string]any{"type": "string"},
					"path":          map[string]any{"type": "string"},
					"glob":          map[string]any{"type": "string"},
					"caseSensitive": map[string]any{"type": "boolean"},
					"fileType":      map[string]any{"type": "string"},
					"multiline":     map[string]any{"type": "boolean"},
					"enclosing":     map[string]any{"type": "boolean"},
					"outputMode":    map[string]any{"type": "string", "enum": []string{"content", "files_with_matches", "count"}},
					"sortBy":        map[string]any{"type": "string", "enum": []string{"path", "mtime"}},
					"contextLines":  map[string]any{"type": "integer", "minimum": 0, "maximum": 20},
					"maxResults":    map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				},
				"required": []string{"type", "pattern"},
			},
		},
		"maxChars":    map[string]any{"type": "integer", "minimum": 1},
		"toolSummary": map[string]any{"type": "string"},
	}

	fullProps := map[string]any{
		"cwd": map[string]any{
			"type":        "string",
			"description": "Absolute workspace root directory (defaults to active MCP workspace).",
		},
		"queries": map[string]any{
			"type":        "array",
			"minItems":    1,
			"maxItems":    20,
			"description": "1 to 20 search specifications executed concurrently with fair water-fill budgeting.",
			"items": map[string]any{
				"type":        "object",
				"description": "Single search query specification.",
				"properties": map[string]any{
					"type": map[string]any{
						"type":        "string",
						"enum":        []string{"text", "regex", "glob", "fuzzy", "git", "symbol", "related"},
						"description": "Search mode: 'text', 'regex', 'glob', 'fuzzy', 'git' (read-only), 'symbol' (definition-first), or 'related' (imports, tests, git co-change).",
					},
					"pattern": map[string]any{
						"type":        "string",
						"description": "Literal term, regular expression, glob pattern, or space-separated read-only git arguments.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Optional workspace-relative subdirectory or file restricting this query.",
					},
					"glob": map[string]any{
						"type":        "string",
						"description": "Optional filename glob filter (for example '*.ts' or '!dist/**').",
					},
					"caseSensitive": map[string]any{
						"type":        "boolean",
						"description": "Case-sensitive matching toggle (defaults to case-insensitive).",
					},
					"fileType": map[string]any{
						"type":        "string",
						"description": "Optional language/type shorthand filter (such as 'js', 'ts', 'py', 'md', 'json').",
					},
					"multiline": map[string]any{
						"type":        "boolean",
						"description": "Allow regex patterns to match across newline boundaries.",
					},
					"enclosing": map[string]any{
						"type":        "boolean",
						"description": "Expand matching lines in text/regex/symbol content queries to their enclosing function/class/section block.",
					},
					"outputMode": map[string]any{
						"type":        "string",
						"enum":        []string{"content", "files_with_matches", "count"},
						"description": "Verbosity: 'content' (lines with numbers, default), 'files_with_matches' (paths only), or 'count' (totals per file).",
					},
					"sortBy": map[string]any{
						"type":        "string",
						"enum":        []string{"path", "mtime"},
						"description": "Matched file ordering: 'path' (lexicographical default) or 'mtime' (newest first).",
					},
					"contextLines": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     20,
						"description": "Surrounding context lines (0-20) shown before and after each match.",
					},
					"maxResults": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     200,
						"description": "Maximum matches (1-200) returned for this query before truncation.",
					},
				},
				"required": []string{"type", "pattern"},
			},
		},
		"maxChars": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"description": "Total UTF-8 character budget across all combined results (default 8500, capped <=8.8 KB).",
		},
		"toolSummary": map[string]any{
			"type":        "string",
			"description": "Brief 2-5 word noun phrase describing this search call.",
		},
	}

	req := []string{"queries"}
	return mcp.Schema{
		Compact: mustJSON(map[string]any{
			"type":       "object",
			"properties": compactProps,
			"required":   req,
		}),
		Full: mustJSON(map[string]any{
			"type":       "object",
			"properties": fullProps,
			"required":   req,
		}),
		Annotations: mustJSON(map[string]any{
			"title":           "Concurrent Workspace & Read-Only Git Search",
			"readOnlyHint":    true,
			"destructiveHint": false,
			"idempotentHint":  true,
			"openWorldHint":   false,
		}),
	}
}

func applyEditsSchema() mcp.Schema {
	compactProps := map[string]any{
		"cwd": map[string]any{"type": "string"},
		"edits": map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": 50,
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
					"hunks": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"target":      map[string]any{"type": "string"},
								"replacement": map[string]any{"type": "string"},
								"startLine":   map[string]any{"type": "integer", "minimum": 1},
								"endLine":     map[string]any{"type": "integer", "minimum": 1},
								"replaceAll":  map[string]any{"type": "boolean"},
							},
							"required": []string{"target", "replacement"},
						},
					},
					"create":    map[string]any{"type": "string"},
					"overwrite": map[string]any{"type": "boolean"},
				},
				"required": []string{"path"},
			},
		},
		"dryRun":           map[string]any{"type": "boolean"},
		"bestEffort":       map[string]any{"type": "boolean"},
		"diff":             map[string]any{"type": "boolean"},
		"verify":           map[string]any{"type": "string"},
		"verifyTimeoutSec": map[string]any{"type": "integer", "minimum": 1, "maximum": 170},
		"maxVerifyChars":   map[string]any{"type": "integer", "minimum": 1},
		"toolSummary":      map[string]any{"type": "string"},
	}

	fullProps := map[string]any{
		"cwd": map[string]any{
			"type":        "string",
			"description": "Absolute workspace root resolving relative paths and running verify.",
		},
		"edits": map[string]any{
			"type":        "array",
			"minItems":    1,
			"maxItems":    50,
			"description": "Ordered batch of 1 to 50 per-file edit entries (group same-file hunks into one entry).",
			"items": map[string]any{
				"type":        "object",
				"description": "Per-file edit operation targeting one workspace path.",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Workspace-relative or in-workspace file path.",
					},
					"hunks": map[string]any{
						"type":        "array",
						"description": "Non-overlapping exact replacement hunks for an existing file.",
						"items": map[string]any{
							"type":        "object",
							"description": "Single exact-match text replacement hunk.",
							"properties": map[string]any{
								"target": map[string]any{
									"type":        "string",
									"description": "Exact existing substring (including whitespace) to locate.",
								},
								"replacement": map[string]any{
									"type":        "string",
									"description": "Replacement string substituted for target (empty string '' deletes target).",
								},
								"startLine": map[string]any{
									"type":        "integer",
									"minimum":     1,
									"description": "Optional 1-based inclusive lower line bound for locating target.",
								},
								"endLine": map[string]any{
									"type":        "integer",
									"minimum":     1,
									"description": "Optional 1-based inclusive upper line bound for locating target.",
								},
								"replaceAll": map[string]any{
									"type":        "boolean",
									"description": "Replace all matches in range when true (default false).",
								},
							},
							"required": []string{"target", "replacement"},
						},
					},
					"create": map[string]any{
						"type":        "string",
						"description": "Full UTF-8 content for creating a file.",
					},
					"overwrite": map[string]any{
						"type":        "boolean",
						"description": "Allow replacing an existing file when creating (default false).",
					},
				},
				"required": []string{"path"},
			},
		},
		"dryRun": map[string]any{
			"type":        "boolean",
			"description": "Validate targets and return diff previews without writing disk changes (default false).",
		},
		"bestEffort": map[string]any{
			"type":        "boolean",
			"description": "Commit valid file edits even if sibling files fail validation (default false).",
		},
		"diff": map[string]any{
			"type":        "boolean",
			"description": "Append compact +/-2-line unified diff hunks in remaining inline budget (default false).",
		},
		"verify": map[string]any{
			"type":        "string",
			"description": "Optional shell command (such as 'npm test' or 'tsc --noEmit') run in cwd after edits commit.",
		},
		"verifyTimeoutSec": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"maximum":     170,
			"description": "Wall-clock timeout in seconds (1-170) for verify before killing its process tree.",
		},
		"maxVerifyChars": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"description": "Maximum UTF-8 characters (up to 7500) kept from filtered verify output.",
		},
		"toolSummary": map[string]any{
			"type":        "string",
			"description": "Brief 2-5 word noun phrase describing this edit batch.",
		},
	}

	req := []string{"edits"}
	return mcp.Schema{
		Compact: mustJSON(map[string]any{
			"type":       "object",
			"properties": compactProps,
			"required":   req,
		}),
		Full: mustJSON(map[string]any{
			"type":       "object",
			"properties": fullProps,
			"required":   req,
		}),
		Annotations: mustJSON(map[string]any{
			"title":           "Atomic Multi-File Edits & Verification",
			"readOnlyHint":    false,
			"destructiveHint": true,
			"idempotentHint":  false,
			"openWorldHint":   false,
		}),
	}
}

func readSlicesSchema() mcp.Schema {
	compactProps := map[string]any{
		"cwd": map[string]any{"type": "string"},
		"outlines": map[string]any{
			"type":     "array",
			"maxItems": 40,
			"items":    map[string]any{"type": "string"},
		},
		"slices": map[string]any{
			"type":     "array",
			"maxItems": 30,
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
					"ranges": map[string]any{
						"type":     "array",
						"minItems": 1,
						"items": map[string]any{
							"type":     "array",
							"minItems": 2,
							"maxItems": 2,
							"items":    map[string]any{"type": "integer", "minimum": 1},
						},
					},
				},
				"required": []string{"path", "ranges"},
			},
		},
		"lineRanges": map[string]any{
			"type":     "array",
			"maxItems": 30,
			"items":    map[string]any{"type": "string"},
		},
		"mode": map[string]any{
			"type": "string",
			"enum": []string{"outline", "skeleton"},
		},
		"symbols": map[string]any{
			"type":     "array",
			"maxItems": 30,
			"items":    map[string]any{"type": "string"},
		},
		"maxChars":    map[string]any{"type": "integer", "minimum": 1},
		"toolSummary": map[string]any{"type": "string"},
	}

	fullProps := map[string]any{
		"cwd": map[string]any{
			"type":        "string",
			"description": "Absolute workspace root resolving relative file paths.",
		},
		"outlines": map[string]any{
			"type":        "array",
			"maxItems":    40,
			"description": "Up to 40 source or .patch/.diff file paths for symbol/hunk outline extraction.",
			"items": map[string]any{
				"type":        "string",
				"description": "Workspace-relative or in-workspace file path to outline.",
			},
		},
		"slices": map[string]any{
			"type":        "array",
			"maxItems":    30,
			"description": "Up to 30 structured line-range read requests.",
			"items": map[string]any{
				"type":        "object",
				"description": "Structured line-range request for one file.",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Workspace-relative or in-workspace file path to slice.",
					},
					"ranges": map[string]any{
						"type":        "array",
						"minItems":    1,
						"description": "One or more 1-based inclusive [startLine, endLine] intervals.",
						"items": map[string]any{
							"type":        "array",
							"minItems":    2,
							"maxItems":    2,
							"description": "Two-element tuple [startLine, endLine] (1-based inclusive, startLine <= endLine).",
							"items": map[string]any{
								"type":        "integer",
								"minimum":     1,
								"description": "1-based positive line number.",
							},
						},
					},
				},
				"required": []string{"path", "ranges"},
			},
		},
		"lineRanges": map[string]any{
			"type":        "array",
			"maxItems":    30,
			"description": "Up to 30 compact shorthand range strings ('path:1-25,60-95').",
			"items": map[string]any{
				"type":        "string",
				"description": "Compact range spec formatted as 'path:start-end[,start2-end2]'.",
			},
		},
		"mode": map[string]any{
			"type":        "string",
			"enum":        []string{"outline", "skeleton"},
			"description": "Outline display mode: 'outline' (default symbol tree) or 'skeleton' (signatures/types without bodies).",
		},
		"symbols": map[string]any{
			"type":        "array",
			"maxItems":    30,
			"description": "Up to 30 symbol slice specs in 'path::sym1,Cls.method' format for direct symbol-body reading.",
			"items": map[string]any{
				"type":        "string",
				"description": "File path and comma-separated symbol names ('path::sym1,Cls.m').",
			},
		},
		"maxChars": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"description": "Maximum total UTF-8 characters across all outlines and slices (default 8500, capped <=8.8 KB).",
		},
		"toolSummary": map[string]any{
			"type":        "string",
			"description": "Brief 2-5 word noun phrase describing this read request.",
		},
	}

	return mcp.Schema{
		Compact: mustJSON(map[string]any{
			"type":       "object",
			"properties": compactProps,
		}),
		Full: mustJSON(map[string]any{
			"type":       "object",
			"properties": fullProps,
		}),
		Annotations: mustJSON(map[string]any{
			"title":           "Read File Symbol Outlines & Line Ranges",
			"readOnlyHint":    true,
			"destructiveHint": false,
			"idempotentHint":  true,
			"openWorldHint":   false,
		}),
	}
}

func runChecksSchema() mcp.Schema {
	compactProps := map[string]any{
		"cwd": map[string]any{"type": "string"},
		"commands": map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": 12,
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":       map[string]any{"type": "string"},
					"command":    map[string]any{"type": "string"},
					"cwd":        map[string]any{"type": "string"},
					"timeoutSec": map[string]any{"type": "integer", "minimum": 1, "maximum": 170},
				},
				"required": []string{"command"},
			},
		},
		"concurrency": map[string]any{"type": "integer", "minimum": 1, "maximum": 8},
		"failFast":    map[string]any{"type": "boolean"},
		"timeoutSec":  map[string]any{"type": "integer", "minimum": 1, "maximum": 170},
		"outputMode":  map[string]any{"type": "string", "enum": []string{"compact", "full"}},
		"maxChars":    map[string]any{"type": "integer", "minimum": 1},
		"toolSummary": map[string]any{"type": "string"},
	}

	fullProps := map[string]any{
		"cwd": map[string]any{
			"type":        "string",
			"description": "Default absolute working directory for check commands.",
		},
		"commands": map[string]any{
			"type":        "array",
			"minItems":    1,
			"maxItems":    12,
			"description": "1 to 12 shell check specifications executed concurrently.",
			"items": map[string]any{
				"type":        "object",
				"description": "Single shell verification command specification.",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Optional short label (such as 'unit' or 'lint') shown in the report.",
					},
					"command": map[string]any{
						"type":        "string",
						"description": "Shell command string to execute.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional per-command working directory override.",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     170,
						"description": "Optional per-command timeout in seconds (1-170).",
					},
				},
				"required": []string{"command"},
			},
		},
		"concurrency": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"maximum":     8,
			"description": "Maximum parallel commands (1-8, default 4).",
		},
		"failFast": map[string]any{
			"type":        "boolean",
			"description": "Stop queuing and cancel in-flight sibling commands on the first failure/error/timeout.",
		},
		"timeoutSec": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"maximum":     170,
			"description": "Default per-command timeout in seconds (1-170, default 60) before process-tree kill.",
		},
		"outputMode": map[string]any{
			"type":        "string",
			"enum":        []string{"compact", "full"},
			"description": "Compression mode: 'compact' (default; error anchors) or 'full' (unfiltered up to maxChars).",
		},
		"maxChars": map[string]any{
			"type":        "integer",
			"minimum":     1,
			"description": "Maximum combined UTF-8 characters across all command outputs (default 8000, capped <=8.8 KB).",
		},
		"toolSummary": map[string]any{
			"type":        "string",
			"description": "Brief 2-5 word noun phrase describing these checks.",
		},
	}

	req := []string{"commands"}
	return mcp.Schema{
		Compact: mustJSON(map[string]any{
			"type":       "object",
			"properties": compactProps,
			"required":   req,
		}),
		Full: mustJSON(map[string]any{
			"type":       "object",
			"properties": fullProps,
			"required":   req,
		}),
		Annotations: mustJSON(map[string]any{
			"title":           "Run Concurrent Shell Verification Checks",
			"readOnlyHint":    false,
			"destructiveHint": true,
			"idempotentHint":  false,
			"openWorldHint":   true,
		}),
	}
}
