#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <ctype.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include "hook_json.h"

/*
 * agy-dart-hook: ultra-light standalone Windows C fast-path front-end for
 * `agy-dart hook pre-tool-use`.
 *
 * Parity contract with internal/hooks/{call,pre_tool_use,verdict}.go:
 * - Intercepts ONLY `pre-tool-use` when the payload is valid JSON <= 64 KiB:
 *   1. Non-guarded tools outside (read, read_file, view_file, bash, pwsh, run_command).
 *   2. Guarded lossless fast-paths (gated on zero user/workspace config & env overrides):
 *      - Zero-SQLite benign reads (AGENTS.md, SKILL.md, /.agents/skills/, /attachments/)
 *      - Simple un-paged shell dump deny on missing target files
 *      - Benign short read-only run_command allowlist (excluding CLI-filtered commands)
 * - Emits exact dialect-matched JSON with 0 bytes on stderr.
 * - For all other guarded tools, config/env overrides, other hook events,
 *   large/malformed payloads, or when AGY_DART_HOOK_FAST_C=0, transparently
 *   forwards raw stdin bytes and command-line arguments to the sibling Go binary
 *   (`agy-dart-go.exe` or `agy-dart.exe`) and relays its exact stdout, stderr,
 *   and exit code.
 */

#define FAST_BUF_CAP 65536
#define NAME_CAP 256
#define ARG_CAP 2048

typedef struct {
    int has_path;
    int path_prio;
    int has_claude_path;
    int claude_path_prio;
    int has_cmd;
    int cmd_prio;
    int has_wait_ms;
    int has_workdir;
    int duplicate_tracked;
    unsigned int seen_mask;
    char path[ARG_CAP];
    char claude_path[ARG_CAP];
    char cmd[ARG_CAP];
} ToolArgs;

typedef struct {
    int has_hook_event_name;
    int has_tool_call_obj;
    int has_tool_name;
    int has_identity_key;
    int has_common;
    int has_workspaces;
    int has_cwd;
    int ambiguous;
    unsigned int top_seen_mask;
    char tool_call_name[NAME_CAP];
    char tool_name[NAME_CAP];
    char cwd[ARG_CAP];
    ToolArgs tc_args;
    ToolArgs ti_args;
} HookMeta;

static void record_arg_path(ToolArgs *args, const char *val, int prio, int claude_prio) {
    if (val[0] == '\0') {
        return;
    }
    if (!args->has_path || prio < args->path_prio) {
        size_t len = strlen(val);
        if (len < sizeof(args->path)) {
            memcpy(args->path, val, len + 1);
            args->has_path = 1;
            args->path_prio = prio;
        }
    }
    if (claude_prio >= 0 && (!args->has_claude_path || claude_prio < args->claude_path_prio)) {
        size_t len = strlen(val);
        if (len < sizeof(args->claude_path)) {
            memcpy(args->claude_path, val, len + 1);
            args->has_claude_path = 1;
            args->claude_path_prio = claude_prio;
        }
    }
}

static void record_arg_cmd(ToolArgs *args, const char *val, int prio) {
    if (val[0] == '\0') {
        return;
    }
    if (!args->has_cmd || prio < args->cmd_prio) {
        size_t len = strlen(val);
        if (len < sizeof(args->cmd)) {
            memcpy(args->cmd, val, len + 1);
            args->has_cmd = 1;
            args->cmd_prio = prio;
        }
    }
}

/* Parse a JSON object representing toolCall.args or tool_input.
 * Only inspects direct child keys so nested fields can never spoof top-level args. */
static int parse_args_object(const char *s, size_t n, size_t *pos, ToolArgs *args, int depth) {
    if (*pos >= n || s[*pos] != '{') {
        return 0;
    }
    (*pos)++;
    skip_ws(s, n, pos);
    if (*pos < n && s[*pos] == '}') {
        (*pos)++;
        return 1;
    }

    for (;;) {
        char key[NAME_CAP];
        skip_ws(s, n, pos);
        if (!parse_json_string(s, n, pos, key, sizeof(key))) {
            return 0;
        }
        skip_ws(s, n, pos);
        if (*pos >= n || s[*pos] != ':') {
            return 0;
        }
        (*pos)++;
        skip_ws(s, n, pos);
        if (*pos >= n) {
            return 0;
        }

        int path_prio = -1;
        int claude_prio = -1;
        int cmd_prio = -1;
        unsigned int bit = 0;

        if (strcmp(key, "Path") == 0) {
            path_prio = 0; bit = 1u << 0;
        } else if (strcmp(key, "path") == 0) {
            path_prio = 1; claude_prio = 1; bit = 1u << 1;
        } else if (strcmp(key, "file_path") == 0) {
            path_prio = 2; claude_prio = 0; bit = 1u << 2;
        } else if (strcmp(key, "filePath") == 0) {
            path_prio = 3; bit = 1u << 3;
        } else if (strcmp(key, "AbsolutePath") == 0) {
            path_prio = 4; bit = 1u << 4;
        } else if (strcmp(key, "absolutePath") == 0) {
            path_prio = 5; bit = 1u << 5;
        } else if (strcmp(key, "CommandLine") == 0) {
            cmd_prio = 0; bit = 1u << 6;
        } else if (strcmp(key, "command") == 0) {
            cmd_prio = 1; bit = 1u << 7;
        } else if (strcmp(key, "cmd") == 0) {
            cmd_prio = 2; bit = 1u << 8;
        }

        if (bit != 0) {
            if (args->seen_mask & bit) {
                args->duplicate_tracked = 1;
            }
            args->seen_mask |= bit;
            if (s[*pos] == '"') {
                char val[ARG_CAP];
                if (!parse_json_string(s, n, pos, val, sizeof(val))) {
                    return 0;
                }
                trim_ascii_inplace(val);
                if (path_prio >= 0) {
                    record_arg_path(args, val, path_prio, claude_prio);
                } else if (cmd_prio >= 0) {
                    record_arg_cmd(args, val, cmd_prio);
                }
            } else {
                if (!skip_json_value(s, n, pos, depth + 1)) {
                    return 0;
                }
            }
        } else if (strcmp(key, "WaitMsBeforeAsync") == 0 || strcmp(key, "waitMsBeforeAsync") == 0) {
            if (!is_json_null_at(s, n, *pos)) {
                args->has_wait_ms = 1;
            }
            if (!skip_json_value(s, n, pos, depth + 1)) {
                return 0;
            }
        } else if (strcmp(key, "workdir") == 0) {
            if (!is_json_null_at(s, n, *pos)) {
                args->has_workdir = 1;
            }
            if (!skip_json_value(s, n, pos, depth + 1)) {
                return 0;
            }
        } else {
            if (!skip_json_value(s, n, pos, depth + 1)) {
                return 0;
            }
        }

        skip_ws(s, n, pos);
        if (*pos >= n) {
            return 0;
        }
        if (s[*pos] == ',') {
            (*pos)++;
            continue;
        }
        if (s[*pos] == '}') {
            (*pos)++;
            return 1;
        }
        return 0;
    }
}

/* Parse top-level JSON object and extract exact fields needed for PreToolUse fast-paths.
 * Returns 1 if the entire payload is a valid JSON object, 0 otherwise. */
static int parse_hook_meta(const char *s, size_t n, HookMeta *out) {
    memset(out, 0, sizeof(*out));
    out->tc_args.path_prio = -1;
    out->tc_args.claude_path_prio = -1;
    out->tc_args.cmd_prio = -1;
    out->ti_args.path_prio = -1;
    out->ti_args.claude_path_prio = -1;
    out->ti_args.cmd_prio = -1;

    size_t pos = 0;
    /* Strip UTF-8 BOM if present. */
    if (n >= 3 && (unsigned char)s[0] == 0xEF && (unsigned char)s[1] == 0xBB && (unsigned char)s[2] == 0xBF) {
        pos = 3;
    }
    skip_ws(s, n, &pos);
    if (pos >= n || s[pos] != '{') {
        return 0;
    }
    pos++;
    skip_ws(s, n, &pos);
    if (pos < n && s[pos] == '}') {
        pos++;
        skip_ws(s, n, &pos);
        return pos == n;
    }

    for (;;) {
        char key[NAME_CAP];
        skip_ws(s, n, &pos);
        if (!parse_json_string(s, n, &pos, key, sizeof(key))) {
            return 0;
        }
        skip_ws(s, n, &pos);
        if (pos >= n || s[pos] != ':') {
            return 0;
        }
        pos++;
        skip_ws(s, n, &pos);
        if (pos >= n) {
            return 0;
        }

        if (strcmp(key, "hook_event_name") == 0) {
            out->has_hook_event_name = 1;
            if (!skip_json_value(s, n, &pos, 1)) {
                return 0;
            }
        } else if (strcmp(key, "tool_name") == 0) {
            if (out->top_seen_mask & (1u << 0)) {
                out->ambiguous = 1;
            }
            out->top_seen_mask |= (1u << 0);
            if (s[pos] == '"') {
                if (!parse_json_string(s, n, &pos, out->tool_name, sizeof(out->tool_name))) {
                    return 0;
                }
                trim_ascii_inplace(out->tool_name);
                out->has_tool_name = 1;
            } else {
                if (!is_json_null_at(s, n, pos)) {
                    out->ambiguous = 1;
                }
                if (!skip_json_value(s, n, &pos, 1)) {
                    return 0;
                }
            }
        } else if (strcmp(key, "tool_input") == 0) {
            if (out->top_seen_mask & (1u << 1)) {
                out->ambiguous = 1;
            }
            out->top_seen_mask |= (1u << 1);
            if (s[pos] == '{') {
                if (!parse_args_object(s, n, &pos, &out->ti_args, 1)) {
                    return 0;
                }
            } else {
                if (!is_json_null_at(s, n, pos)) {
                    out->ambiguous = 1;
                }
                if (!skip_json_value(s, n, &pos, 1)) {
                    return 0;
                }
            }
        } else if (strcmp(key, "toolCall") == 0) {
            if (out->top_seen_mask & (1u << 2)) {
                out->ambiguous = 1;
            }
            out->top_seen_mask |= (1u << 2);
            if (s[pos] == '{') {
                out->has_tool_call_obj = 1;
                unsigned int tc_seen = 0;
                pos++;
                skip_ws(s, n, &pos);
                if (pos < n && s[pos] == '}') {
                    pos++;
                } else {
                    for (;;) {
                        char subkey[NAME_CAP];
                        skip_ws(s, n, &pos);
                        if (!parse_json_string(s, n, &pos, subkey, sizeof(subkey))) {
                            return 0;
                        }
                        skip_ws(s, n, &pos);
                        if (pos >= n || s[pos] != ':') {
                            return 0;
                        }
                        pos++;
                        skip_ws(s, n, &pos);
                        if (pos >= n) {
                            return 0;
                        }
                        if (strcmp(subkey, "name") == 0) {
                            if (tc_seen & (1u << 0)) {
                                out->ambiguous = 1;
                            }
                            tc_seen |= (1u << 0);
                            if (s[pos] == '"') {
                                if (!parse_json_string(s, n, &pos, out->tool_call_name, sizeof(out->tool_call_name))) {
                                    return 0;
                                }
                                trim_ascii_inplace(out->tool_call_name);
                            } else {
                                if (!is_json_null_at(s, n, pos)) {
                                    out->ambiguous = 1;
                                }
                                if (!skip_json_value(s, n, &pos, 2)) {
                                    return 0;
                                }
                            }
                        } else if (strcmp(subkey, "args") == 0) {
                            if (tc_seen & (1u << 1)) {
                                out->ambiguous = 1;
                            }
                            tc_seen |= (1u << 1);
                            if (s[pos] == '{') {
                                if (!parse_args_object(s, n, &pos, &out->tc_args, 2)) {
                                    return 0;
                                }
                            } else {
                                if (!is_json_null_at(s, n, pos)) {
                                    out->ambiguous = 1;
                                }
                                if (!skip_json_value(s, n, &pos, 2)) {
                                    return 0;
                                }
                            }
                        } else {
                            if (!skip_json_value(s, n, &pos, 2)) {
                                return 0;
                            }
                        }
                        skip_ws(s, n, &pos);
                        if (pos >= n) {
                            return 0;
                        }
                        if (s[pos] == ',') {
                            pos++;
                            continue;
                        }
                        if (s[pos] == '}') {
                            pos++;
                            break;
                        }
                        return 0;
                    }
                }
            } else {
                if (!is_json_null_at(s, n, pos)) {
                    out->ambiguous = 1;
                }
                if (!skip_json_value(s, n, &pos, 1)) {
                    return 0;
                }
            }
        } else if (strcmp(key, "conversationId") == 0 ||
                   strcmp(key, "conversation_id") == 0 ||
                   strcmp(key, "sessionId") == 0 ||
                   strcmp(key, "session_id") == 0 ||
                   strcmp(key, "threadId") == 0 ||
                   strcmp(key, "thread_id") == 0) {
            out->has_identity_key = 1;
            if (!skip_json_value(s, n, &pos, 1)) {
                return 0;
            }
        } else if (strcmp(key, "cwd") == 0) {
            if (out->top_seen_mask & (1u << 3)) {
                out->ambiguous = 1;
            }
            out->top_seen_mask |= (1u << 3);
            if (s[pos] == '"') {
                if (!parse_json_string(s, n, &pos, out->cwd, sizeof(out->cwd))) {
                    return 0;
                }
                trim_ascii_inplace(out->cwd);
                if (out->cwd[0] != '\0') {
                    out->has_cwd = 1;
                }
            } else {
                if (!is_json_null_at(s, n, pos)) {
                    out->ambiguous = 1;
                }
                if (!skip_json_value(s, n, &pos, 1)) {
                    return 0;
                }
            }
        } else if (strcmp(key, "common") == 0) {
            if (!is_json_null_at(s, n, pos)) {
                out->has_common = 1;
            }
            if (!skip_json_value(s, n, &pos, 1)) {
                return 0;
            }
        } else if (strcmp(key, "workspacePaths") == 0 ||
                   strcmp(key, "workspace_paths") == 0 ||
                   strcmp(key, "workspaceRoots") == 0 ||
                   strcmp(key, "workspace_roots") == 0) {
            if (!is_json_null_at(s, n, pos)) {
                out->has_workspaces = 1;
            }
            if (!skip_json_value(s, n, &pos, 1)) {
                return 0;
            }
        } else {
            if (!skip_json_value(s, n, &pos, 1)) {
                return 0;
            }
        }

        skip_ws(s, n, &pos);
        if (pos >= n) {
            return 0;
        }
        if (s[pos] == ',') {
            pos++;
            continue;
        }
        if (s[pos] == '}') {
            pos++;
            break;
        }
        return 0;
    }

    skip_ws(s, n, &pos);
    return pos == n;
}

static int is_guarded_pre_tool(const char *name) {
    if (!name || name[0] == '\0') {
        return 0;
    }
    return ascii_eq_ci(name, "read") ||
           ascii_eq_ci(name, "read_file") ||
           ascii_eq_ci(name, "view_file") ||
           ascii_eq_ci(name, "bash") ||
           ascii_eq_ci(name, "pwsh") ||
           ascii_eq_ci(name, "run_command");
}

static int file_exists_w(const wchar_t *path) {
    DWORD attr = GetFileAttributesW(path);
    return attr != INVALID_FILE_ATTRIBUTES && (attr & FILE_ATTRIBUTE_DIRECTORY) == 0;
}

static int resolve_go_binary(wchar_t *out, DWORD out_cap) {
    DWORD env_len = GetEnvironmentVariableW(L"AGY_DART_GO_BIN", out, out_cap);
    if (env_len > 0 && env_len < out_cap && file_exists_w(out)) {
        return 1;
    }
    wchar_t self_path[MAX_PATH * 2];
    DWORD n = GetModuleFileNameW(NULL, self_path, (DWORD)(sizeof(self_path) / sizeof(self_path[0])));
    if (n == 0 || n >= sizeof(self_path) / sizeof(self_path[0])) {
        return 0;
    }
    wchar_t *slash = wcsrchr(self_path, L'\\');
    if (!slash) {
        return 0;
    }
    *(slash + 1) = L'\0';

    const wchar_t *candidates[] = { L"agy-dart-go.exe", L"agy-dart.exe" };
    for (size_t i = 0; i < sizeof(candidates) / sizeof(candidates[0]); i++) {
        if (wcslen(self_path) + wcslen(candidates[i]) + 1 < out_cap) {
            wcscpy_s(out, out_cap, self_path);
            wcscat_s(out, out_cap, candidates[i]);
            if (file_exists_w(out)) {
                return 1;
            }
        }
    }
    return 0;
}

static int append_quoted_w(wchar_t *dst, size_t cap, const wchar_t *arg) {
    if (cap == 0) {
        return 0;
    }
    size_t len = wcslen(dst);
    if (len >= cap) {
        return 0;
    }
    if (len > 0) {
        if (len + 1 >= cap) {
            return 0;
        }
        dst[len++] = L' ';
        dst[len] = L'\0';
    }
    int need_quotes = (arg[0] == L'\0');
    for (const wchar_t *p = arg; *p; p++) {
        if (*p == L' ' || *p == L'\t' || *p == L'"') {
            need_quotes = 1;
            break;
        }
    }
    if (!need_quotes) {
        size_t alen = wcslen(arg);
        if (alen >= cap - len) {
            return 0;
        }
        wmemcpy(dst + len, arg, alen + 1);
        return 1;
    }
    if (len + 1 >= cap) {
        return 0;
    }
    dst[len++] = L'"';
    const wchar_t *p = arg;
    while (*p) {
        size_t bs = 0;
        while (*p == L'\\') {
            bs++;
            p++;
        }
        if (*p == L'\0') {
            if (cap - len < 2 || bs > (cap - len - 2) / 2) {
                return 0;
            }
            for (size_t i = 0; i < bs * 2; i++) {
                dst[len++] = L'\\';
            }
            break;
        }
        if (*p == L'"') {
            if (cap - len < 4 || bs > (cap - len - 4) / 2) {
                return 0;
            }
            for (size_t i = 0; i < bs * 2 + 1; i++) {
                dst[len++] = L'\\';
            }
            dst[len++] = L'"';
        } else {
            if (cap - len < 3 || bs > cap - len - 3) {
                return 0;
            }
            for (size_t i = 0; i < bs; i++) {
                dst[len++] = L'\\';
            }
            dst[len++] = *p;
        }
        p++;
    }
    if (len + 1 >= cap) {
        return 0;
    }
    dst[len++] = L'"';
    dst[len] = L'\0';
    return 1;
}

static int forward_to_go(int argc, wchar_t **argv, int inject_hook_verb, const char *buf, size_t buf_len, int stdin_eof) {
    wchar_t go_bin[MAX_PATH * 2];
    if (!resolve_go_binary(go_bin, (DWORD)(sizeof(go_bin) / sizeof(go_bin[0])))) {
        /* Fail-open with empty JSON object and 0-byte stderr. */
        DWORD nw = 0;
        WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), "{}\n", 3, &nw, NULL);
        return 0;
    }

    wchar_t cmdline[8192];
    size_t cmdline_cap = sizeof(cmdline) / sizeof(cmdline[0]);
    cmdline[0] = L'\0';
    int ok = append_quoted_w(cmdline, cmdline_cap, go_bin);
    if (ok && inject_hook_verb) {
        ok = append_quoted_w(cmdline, cmdline_cap, L"hook");
    }
    for (int i = 1; ok && i < argc; i++) {
        ok = append_quoted_w(cmdline, cmdline_cap, argv[i]);
    }
    if (!ok) {
        DWORD nw = 0;
        WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), "{}\n", 3, &nw, NULL);
        return 0;
    }

    SECURITY_ATTRIBUTES sa;
    memset(&sa, 0, sizeof(sa));
    sa.nLength = sizeof(sa);
    sa.bInheritHandle = TRUE;

    HANDLE pipe_r = NULL, pipe_w = NULL;
    if (!CreatePipe(&pipe_r, &pipe_w, &sa, 0)) {
        DWORD nw = 0;
        WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), "{}\n", 3, &nw, NULL);
        return 0;
    }
    SetHandleInformation(pipe_w, HANDLE_FLAG_INHERIT, 0);

    STARTUPINFOW si;
    PROCESS_INFORMATION pi;
    memset(&si, 0, sizeof(si));
    memset(&pi, 0, sizeof(pi));
    si.cb = sizeof(si);
    si.dwFlags = STARTF_USESTDHANDLES;
    si.hStdInput = pipe_r;
    si.hStdOutput = GetStdHandle(STD_OUTPUT_HANDLE);
    si.hStdError = GetStdHandle(STD_ERROR_HANDLE);

    if (!CreateProcessW(go_bin, cmdline, NULL, NULL, TRUE, 0, NULL, NULL, &si, &pi)) {
        CloseHandle(pipe_r);
        CloseHandle(pipe_w);
        DWORD nw = 0;
        WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), "{}\n", 3, &nw, NULL);
        return 0;
    }
    CloseHandle(pipe_r);

    size_t sent = 0;
    while (sent < buf_len) {
        DWORD nw = 0;
        if (!WriteFile(pipe_w, buf + sent, (DWORD)(buf_len - sent), &nw, NULL) || nw == 0) {
            break;
        }
        sent += nw;
    }
    if (!stdin_eof) {
        HANDLE hIn = GetStdHandle(STD_INPUT_HANDLE);
        char chunk[16384];
        DWORD nr = 0;
        while (ReadFile(hIn, chunk, sizeof(chunk), &nr, NULL) && nr > 0) {
            DWORD off = 0;
            while (off < nr) {
                DWORD nw = 0;
                if (!WriteFile(pipe_w, chunk + off, nr - off, &nw, NULL) || nw == 0) {
                    break;
                }
                off += nw;
            }
        }
    }
    CloseHandle(pipe_w);

    WaitForSingleObject(pi.hProcess, INFINITE);
    DWORD exit_code = 0;
    GetExitCodeProcess(pi.hProcess, &exit_code);
    CloseHandle(pi.hThread);
    CloseHandle(pi.hProcess);
    return (int)exit_code;
}

static int is_pre_tool_use_invocation(int argc, wchar_t **argv, int *needs_hook_verb) {
    *needs_hook_verb = 0;
    if (argc == 3 && _wcsicmp(argv[1], L"hook") == 0 && _wcsicmp(argv[2], L"pre-tool-use") == 0) {
        return 1;
    }
    if (argc == 2 && _wcsicmp(argv[1], L"pre-tool-use") == 0) {
        *needs_hook_verb = 1;
        return 1;
    }
    return 0;
}

/* Returns 1 if env var is non-empty after trim, 0 if unset/empty, -1 on buffer overflow. */
static int env_get_trimmed_w(const wchar_t *name, wchar_t *out, DWORD out_cap) {
    DWORD n = GetEnvironmentVariableW(name, out, out_cap);
    if (n == 0) {
        if (out_cap > 0) {
            out[0] = L'\0';
        }
        return 0;
    }
    if (n >= out_cap) {
        if (out_cap > 0) {
            out[0] = L'\0';
        }
        return -1;
    }
    size_t start = 0;
    size_t end = (size_t)n;
    while (start < end && (out[start] == L' ' || out[start] == L'\t' || out[start] == L'\r' || out[start] == L'\n')) {
        start++;
    }
    while (end > start && (out[end - 1] == L' ' || out[end - 1] == L'\t' || out[end - 1] == L'\r' || out[end - 1] == L'\n')) {
        end--;
    }
    size_t new_len = end - start;
    if (start > 0 && new_len > 0) {
        memmove(out, out + start, new_len * sizeof(wchar_t));
    }
    out[new_len] = L'\0';
    return new_len > 0 ? 1 : 0;
}

static int env_is_unset_w(const wchar_t *name) {
    wchar_t val[256];
    return env_get_trimmed_w(name, val, (DWORD)(sizeof(val) / sizeof(val[0]))) == 0;
}

static int env_equals_ci(const wchar_t *name, const wchar_t *expected) {
    wchar_t val[64];
    if (env_get_trimmed_w(name, val, (DWORD)(sizeof(val) / sizeof(val[0]))) != 1) {
        return 0;
    }
    return _wcsicmp(val, expected) == 0;
}

static int path_absent_w(const wchar_t *path) {
    DWORD attr = GetFileAttributesW(path);
    if (attr != INVALID_FILE_ATTRIBUTES) {
        return 0;
    }
    DWORD err = GetLastError();
    return err == ERROR_FILE_NOT_FOUND || err == ERROR_PATH_NOT_FOUND;
}

static int join_path_w(wchar_t *out, size_t out_cap, const wchar_t *dir, const wchar_t *rel) {
    size_t dlen = wcslen(dir);
    size_t rlen = wcslen(rel);
    while (dlen > 0 && (dir[dlen - 1] == L'\\' || dir[dlen - 1] == L'/')) {
        dlen--;
    }
    if (dlen + 1 + rlen + 1 > out_cap) {
        return 0;
    }
    if (dlen > 0) {
        wmemcpy(out, dir, dlen);
    }
    out[dlen] = L'\\';
    wmemcpy(out + dlen + 1, rel, rlen + 1);
    return 1;
}

static int utf8_to_wide(const char *src, wchar_t *dst, int dst_cap) {
    if (!src || src[0] == '\0' || dst_cap <= 1) {
        return 0;
    }
    int n = MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, src, -1, dst, dst_cap);
    return n > 0 && n <= dst_cap;
}

static int dir_has_no_workspace_overrides_w(const wchar_t *dir) {
    static const wchar_t *const rels[] = {
        L".agy-dart.json",
        L".agy-dart\\config.json",
        L".agents\\agy-dart.json",
        L".agy-dart\\filters.json"
    };
    wchar_t full[MAX_PATH * 4];
    for (size_t i = 0; i < sizeof(rels) / sizeof(rels[0]); i++) {
        const wchar_t *check = rels[i];
        if (dir != NULL && dir[0] != L'\0') {
            if (!join_path_w(full, sizeof(full) / sizeof(full[0]), dir, rels[i])) {
                return 0;
            }
            check = full;
        }
        if (!path_absent_w(check)) {
            return 0;
        }
    }
    return 1;
}

static int check_home_no_overrides_w(const wchar_t *env_name, int also_root_config) {
    wchar_t base[MAX_PATH * 2];
    int rc = env_get_trimmed_w(env_name, base, (DWORD)(sizeof(base) / sizeof(base[0])));
    if (rc < 0) {
        return 0;
    }
    if (rc == 0) {
        return 1;
    }
    wchar_t full[MAX_PATH * 4];
    if (!join_path_w(full, sizeof(full) / sizeof(full[0]), base, L".agy-dart\\config.json") || !path_absent_w(full)) {
        return 0;
    }
    if (!join_path_w(full, sizeof(full) / sizeof(full[0]), base, L".agy-dart\\filters.json") || !path_absent_w(full)) {
        return 0;
    }
    if (also_root_config) {
        if (!join_path_w(full, sizeof(full) / sizeof(full[0]), base, L"config.json") || !path_absent_w(full)) {
            return 0;
        }
    }
    return 1;
}

/* Strict safety gate for all guarded C fast-paths. Any config/env/workspace override
 * forces an immediate fallback to Go so runtime behavior stays 100% identical. */
static int can_use_guarded_c_fastpath(const HookMeta *meta) {
    if (meta->ambiguous || meta->has_common || meta->has_workspaces) {
        return 0;
    }

    wchar_t sfg[64];
    int sfg_rc = env_get_trimmed_w(L"AGY_DART_SENSITIVE_FILE_GUARD", sfg, (DWORD)(sizeof(sfg) / sizeof(sfg[0])));
    if (sfg_rc < 0 || (sfg_rc == 1 && _wcsicmp(sfg, L"off") != 0)) {
        return 0;
    }

    static const wchar_t *const blocked_envs[] = {
        L"AGY_DART_READ_HOOK",
        L"AGY_DART_DISABLE_READ_HOOK",
        L"AGY_DART_READ_GUARD_MODE",
        L"AGY_DART_CLI_FILTER",
        L"AGY_DART_DISABLE_CLI_FILTER",
        L"AGY_DART_SHELL_DUMP_MAX_BYTES",
        L"AGY_DART_STALL_WATCHDOG",
        L"AGY_DART_DISABLE_STALL_WATCHDOG",
        L"AGY_DART_DAEMON_AUTO_PROMOTE_MIN_TIMEOUT_SEC",
        L"AGY_DART_CONFIG_PATH",
        L"AGY_DART_FILTERS_PATH",
        L"AGY_DART_DEBUG_LOG"
    };
    for (size_t i = 0; i < sizeof(blocked_envs) / sizeof(blocked_envs[0]); i++) {
        if (!env_is_unset_w(blocked_envs[i])) {
            return 0;
        }
    }

    if (!check_home_no_overrides_w(L"USERPROFILE", 0) ||
        !check_home_no_overrides_w(L"HOME", 0) ||
        !check_home_no_overrides_w(L"AGY_DART_HOME", 1)) {
        return 0;
    }

    if (!dir_has_no_workspace_overrides_w(NULL)) {
        return 0;
    }

    if (meta->has_cwd) {
        wchar_t wcwd[MAX_PATH * 4];
        if (!utf8_to_wide(meta->cwd, wcwd, (int)(sizeof(wcwd) / sizeof(wcwd[0])))) {
            return 0;
        }
        if (!dir_has_no_workspace_overrides_w(wcwd)) {
            return 0;
        }
    }

    return 1;
}

static int get_effective_db_path_w(wchar_t *out, DWORD out_cap) {
    int rc = env_get_trimmed_w(L"AGY_DART_DB_PATH", out, out_cap);
    if (rc != 0) {
        return rc;
    }
    rc = env_get_trimmed_w(L"CONTEXT_MODE_DB_PATH", out, out_cap);
    if (rc != 0) {
        return rc;
    }
    /* Match Go config.Snapshot.EffectiveDBPath (de3ddd7): fall back to ~/.agy-dart/context.db. */
    wchar_t home[MAX_PATH * 2];
    rc = env_get_trimmed_w(L"USERPROFILE", home, (DWORD)(sizeof(home) / sizeof(home[0])));
    if (rc < 0) {
        return -1;
    }
    if (rc == 0) {
        rc = env_get_trimmed_w(L"HOME", home, (DWORD)(sizeof(home) / sizeof(home[0])));
        if (rc < 0) {
            return -1;
        }
    }
    if (rc == 0) {
        return 0;
    }
    if (!join_path_w(out, (size_t)out_cap, home, L".agy-dart\\context.db")) {
        out[0] = L'\0';
        return -1;
    }
    return 1;
}

static int db_parent_dir_exists_w(const wchar_t *db_path) {
    const wchar_t *last_bs = wcsrchr(db_path, L'\\');
    const wchar_t *last_fs = wcsrchr(db_path, L'/');
    const wchar_t *sep = last_bs;
    if (last_fs && (!sep || last_fs > sep)) {
        sep = last_fs;
    }
    if (!sep) {
        return 1;
    }
    size_t len = (size_t)(sep - db_path);
    if (len == 0) {
        return 1;
    }
    wchar_t dir[MAX_PATH * 4];
    if (len + 2 >= sizeof(dir) / sizeof(dir[0])) {
        return 0;
    }
    wmemcpy(dir, db_path, len);
    if (len == 2 && dir[1] == L':') {
        dir[len++] = L'\\';
    }
    dir[len] = L'\0';
    DWORD attr = GetFileAttributesW(dir);
    return attr != INVALID_FILE_ATTRIBUTES && (attr & FILE_ATTRIBUTE_DIRECTORY) != 0;
}

static void emit_stdout(const char *s, size_t len) {
    DWORD nw = 0;
    WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), s, (DWORD)len, &nw, NULL);
}

static void emit_allow(int is_claude) {
    const char *reply = is_claude ? "{}\n" : "{\"decision\":\"allow\"}\n";
    emit_stdout(reply, strlen(reply));
}

/* Fast-path 1: Zero-SQLite benign read matching internal/hooks/pre_tool_use.go:65,1623. */
static int is_benign_zero_sqlite_read_path(const char *path) {
    if (!path || path[0] == '\0') {
        return 0;
    }
    size_t len = strlen(path);
    if (len >= ARG_CAP) {
        return 0;
    }

    char norm[ARG_CAP];
    for (size_t i = 0; i < len; i++) {
        unsigned char c = (unsigned char)path[i];
        if (c < 0x20 || c == 0x7F || c == '"' || c == '\'' || c == '#') {
            return 0;
        }
        if (c == ':') {
            if (!(i == 1 && isalpha((unsigned char)path[0]) && len >= 3 && (path[2] == '/' || path[2] == '\\'))) {
                return 0;
            }
        }
        if (c == '\\') {
            norm[i] = '/';
        } else if (c >= 'A' && c <= 'Z') {
            norm[i] = (char)(c + ('a' - 'A'));
        } else {
            norm[i] = (char)c;
        }
    }
    norm[len] = '\0';

    /* Reject traversal or trailing directory markers so filepath.Clean cannot change the basename/dir. */
    if (strstr(norm, "..") != NULL) {
        return 0;
    }
    if (norm[len - 1] == '/' || strcmp(norm, ".") == 0) {
        return 0;
    }
    if (len >= 2 && norm[len - 2] == '/' && norm[len - 1] == '.') {
        return 0;
    }

    const char *slash = strrchr(norm, '/');
    const char *base = slash ? (slash + 1) : norm;
    if (strcmp(base, "agents.md") == 0 || strcmp(base, "skill.md") == 0) {
        return 1;
    }
    if (strstr(norm, "/.agents/skills/") != NULL || strncmp(norm, ".agents/skills/", 15) == 0) {
        return 1;
    }
    if (strstr(norm, "/attachments/") != NULL || strncmp(norm, "attachments/", 12) == 0) {
        return 1;
    }
    return 0;
}

static int try_fast_benign_read(const ToolArgs *args, int is_claude_read, int is_claude) {
    if (args->duplicate_tracked || args->has_workdir) {
        return 0;
    }
    const char *path = NULL;
    if (is_claude_read) {
        if (args->has_claude_path) {
            path = args->claude_path;
        }
    } else if (args->has_path) {
        path = args->path;
    }
    if (!path || !is_benign_zero_sqlite_read_path(path)) {
        return 0;
    }
    emit_allow(is_claude);
    return 1;
}

/* Fast-path 2: Simple un-paged shell dump deny matching internal/hooks/pre_tool_use.go (Fast + handleCommandSlow). */
static int try_fast_shell_dump_deny(const HookMeta *meta, const ToolArgs *args, int is_claude) {
    (void)meta;
    if (args->duplicate_tracked || args->has_wait_ms || args->has_workdir || !args->has_cmd) {
        return 0;
    }

    wchar_t db_path[MAX_PATH * 4];
    int db_rc = get_effective_db_path_w(db_path, (DWORD)(sizeof(db_path) / sizeof(db_path[0])));
    if (db_rc < 0) {
        return 0;
    }
    int db_exists = (db_rc == 1 && GetFileAttributesW(db_path) != INVALID_FILE_ATTRIBUTES);
    if (db_exists) {
        /* Forward to Go whenever the DB exists so shell_dump_guard telemetry is recorded even for anonymous sessions. */
        return 0;
    }

    const char *cmd = args->cmd;
    size_t len = strlen(cmd);
    if (len == 0 || len >= ARG_CAP) {
        return 0;
    }

    /* Reject shell operators, limiters, quotes, env vars, escapes, and non-ASCII bytes. */
    for (size_t i = 0; i < len; i++) {
        unsigned char c = (unsigned char)cmd[i];
        if (c < 0x20 || c >= 0x7F) {
            return 0;
        }
        switch (c) {
            case '|': case '>': case '<': case '&': case ';':
            case '$': case '*': case '?': case '(': case ')':
            case '`': case '=': case '"': case '\'': case '%':
            case '~': case '\\': case ',': case '#':
                return 0;
            default:
                break;
        }
    }

    size_t i = 0;
    size_t verb_len = 0;
    if (len >= 11 && _strnicmp(cmd, "get-content", 11) == 0) {
        verb_len = 11;
    } else if (len >= 4 && _strnicmp(cmd, "type", 4) == 0) {
        verb_len = 4;
    } else if (len >= 3 && _strnicmp(cmd, "cat", 3) == 0) {
        verb_len = 3;
    } else if (len >= 2 && _strnicmp(cmd, "gc", 2) == 0) {
        verb_len = 2;
    } else {
        return 0;
    }
    i = verb_len;
    if (i + 4 <= len && _strnicmp(cmd + i, ".exe", 4) == 0) {
        i += 4;
    }
    if (i >= len || (cmd[i] != ' ' && cmd[i] != '\t')) {
        return 0;
    }
    while (i < len && (cmd[i] == ' ' || cmd[i] == '\t')) {
        i++;
    }
    if (i >= len) {
        return 0;
    }

    size_t t_start = i;
    while (i < len && cmd[i] != ' ' && cmd[i] != '\t') {
        i++;
    }
    size_t t_len = i - t_start;
    while (i < len && (cmd[i] == ' ' || cmd[i] == '\t')) {
        i++;
    }
    /* Must be a single plain non-flag argument. */
    if (i != len || t_len == 0 || t_len >= 512) {
        return 0;
    }

    char target[512];
    memcpy(target, cmd + t_start, t_len);
    target[t_len] = '\0';

    if (target[0] == '-') {
        return 0;
    }
    if (strstr(target, "cli-filter") != NULL) {
        return 0;
    }
    for (size_t k = 0; k < t_len; k++) {
        if (target[k] == ':') {
            if (!(k == 1 && isalpha((unsigned char)target[0]) && t_len >= 3 && target[2] == '/')) {
                return 0;
            }
        }
    }

    wchar_t wtarget[MAX_PATH * 2];
    if (!utf8_to_wide(target, wtarget, (int)(sizeof(wtarget) / sizeof(wtarget[0])))) {
        return 0;
    }
    if (!path_absent_w(wtarget)) {
        return 0;
    }

    int is_abs = (t_len >= 3 && isalpha((unsigned char)target[0]) && target[1] == ':' && target[2] == '/') ||
                 (target[0] == '/');
    if (meta->has_cwd && !is_abs) {
        wchar_t wcwd[MAX_PATH * 4];
        wchar_t wjoined[MAX_PATH * 4];
        if (!utf8_to_wide(meta->cwd, wcwd, (int)(sizeof(wcwd) / sizeof(wcwd[0])))) {
            return 0;
        }
        if (!join_path_w(wjoined, sizeof(wjoined) / sizeof(wjoined[0]), wcwd, wtarget)) {
            return 0;
        }
        if (!path_absent_w(wjoined)) {
            return 0;
        }
    }

    char out[1536];
    int written = 0;
    if (is_claude) {
        written = _snprintf_s(
            out, sizeof(out), _TRUNCATE,
            "{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\","
            "\"permissionDecisionReason\":\"[agy-dart protection] Command matches an un-paged file dump ('%s') "
            "that could flood the context window. Use ctx_execute or append '| Select-Object -First 50' / '| head -n 50'.\"}}\n",
            target);
    } else {
        written = _snprintf_s(
            out, sizeof(out), _TRUNCATE,
            "{\"decision\":\"deny\",\"reason\":\"[agy-dart protection] Command matches an un-paged file dump ('%s') "
            "that could flood the context window. Use ctx_execute or append '| Select-Object -First 50' / '| head -n 50'.\"}\n",
            target);
    }
    if (written <= 0 || (size_t)written >= sizeof(out)) {
        return 0;
    }
    emit_stdout(out, (size_t)written);
    return 1;
}

/* Fast-path 3: Benign short read-only run_command allowlist.
 * Strictly excludes `git status` (which is rewritten by builtin rule `git-status`). */
static int is_benign_readonly_command(const char *cmd) {
    if (!cmd || cmd[0] == '\0') {
        return 0;
    }
    for (const char *p = cmd; *p; p++) {
        unsigned char c = (unsigned char)*p;
        if (c < 0x20 || c >= 0x7F) {
            return 0;
        }
        switch (c) {
            case '|': case '&': case ';': case '>': case '<': case '`':
            case '$': case '(': case ')': case '{': case '}': case '*':
            case '?': case '%': case '\'': case '"':
                return 0;
            default:
                break;
        }
    }
    static const char *const allowlist[] = {
        "git status --short",
        "git status --porcelain",
        "git status -s",
        "git branch",
        "git rev-parse HEAD",
        "go version",
        "node -v",
        "node --version",
        "pwd"
    };
    for (size_t i = 0; i < sizeof(allowlist) / sizeof(allowlist[0]); i++) {
        if (strcmp(cmd, allowlist[i]) == 0) {
            return 1;
        }
    }
    return 0;
}

static int try_fast_benign_run_command(const HookMeta *meta, const ToolArgs *args, int is_claude) {
    if (args->duplicate_tracked || args->has_wait_ms || args->has_workdir || !args->has_cmd) {
        return 0;
    }
    if (meta->has_identity_key || !env_is_unset_w(L"ANTIGRAVITY_CONVERSATION_ID")) {
        return 0;
    }
    if (!is_benign_readonly_command(args->cmd)) {
        return 0;
    }

    wchar_t db_path[MAX_PATH * 4];
    int db_rc = get_effective_db_path_w(db_path, (DWORD)(sizeof(db_path) / sizeof(db_path[0])));
    if (db_rc <= 0) {
        return 0;
    }
    if (GetFileAttributesW(db_path) == INVALID_FILE_ATTRIBUTES && !db_parent_dir_exists_w(db_path)) {
        return 0;
    }
    emit_allow(is_claude);
    return 1;
}

static int try_guarded_c_fastpath(const HookMeta *meta, int is_claude) {
    if (!can_use_guarded_c_fastpath(meta)) {
        return 0;
    }

    if (meta->has_tool_call_obj) {
        if (strcmp(meta->tool_call_name, "read_file") == 0 || strcmp(meta->tool_call_name, "view_file") == 0) {
            return try_fast_benign_read(&meta->tc_args, 0, is_claude);
        }
        if (strcmp(meta->tool_call_name, "run_command") == 0) {
            if (try_fast_shell_dump_deny(meta, &meta->tc_args, is_claude)) {
                return 1;
            }
            return try_fast_benign_run_command(meta, &meta->tc_args, is_claude);
        }
        return 0;
    }

    if (meta->has_tool_name) {
        if (ascii_eq_ci(meta->tool_name, "read")) {
            return try_fast_benign_read(&meta->ti_args, 1, is_claude);
        }
        if (strcmp(meta->tool_name, "read_file") == 0 || strcmp(meta->tool_name, "view_file") == 0) {
            return try_fast_benign_read(&meta->ti_args, 0, is_claude);
        }
        if (ascii_eq_ci(meta->tool_name, "bash") ||
            ascii_eq_ci(meta->tool_name, "pwsh") ||
            strcmp(meta->tool_name, "run_command") == 0) {
            if (try_fast_shell_dump_deny(meta, &meta->ti_args, is_claude)) {
                return 1;
            }
            return try_fast_benign_run_command(meta, &meta->ti_args, is_claude);
        }
    }

    return 0;
}

int wmain(int argc, wchar_t **argv) {
    int needs_hook_verb = 0;
    int is_pre = is_pre_tool_use_invocation(argc, argv, &needs_hook_verb);

    if (!is_pre || env_equals_ci(L"AGY_DART_HOOK_FAST_C", L"0")) {
        /* If user passed a bare hook event like `post-tool-use`, inject `hook`. */
        int inject = needs_hook_verb;
        if (!is_pre && argc >= 2 &&
            (_wcsicmp(argv[1], L"post-tool-use") == 0 ||
             _wcsicmp(argv[1], L"pre-invocation") == 0 ||
             _wcsicmp(argv[1], L"session-start") == 0 ||
             _wcsicmp(argv[1], L"stop") == 0)) {
            inject = 1;
        }
        return forward_to_go(argc, argv, inject, NULL, 0, 0);
    }

    static char buf[FAST_BUF_CAP];
    size_t total = 0;
    int stdin_eof = 0;
    HANDLE hIn = GetStdHandle(STD_INPUT_HANDLE);
    while (total < sizeof(buf)) {
        DWORD nr = 0;
        BOOL ok = ReadFile(hIn, buf + total, (DWORD)(sizeof(buf) - total), &nr, NULL);
        if (!ok || nr == 0) {
            stdin_eof = 1;
            break;
        }
        total += nr;
    }

    if (!stdin_eof) {
        /* Payload exceeded 64 KiB; stream the entire payload cleanly to Go. */
        return forward_to_go(argc, argv, needs_hook_verb, buf, total, 0);
    }

    HookMeta meta;
    if (!parse_hook_meta(buf, total, &meta) || meta.ambiguous) {
        return forward_to_go(argc, argv, needs_hook_verb, buf, total, 1);
    }

    const char *effective_tool = NULL;
    if (meta.has_tool_call_obj) {
        if (meta.tool_call_name[0] == '\0') {
            return forward_to_go(argc, argv, needs_hook_verb, buf, total, 1);
        }
        effective_tool = meta.tool_call_name;
    } else if (meta.has_tool_name) {
        if (meta.tool_name[0] == '\0') {
            return forward_to_go(argc, argv, needs_hook_verb, buf, total, 1);
        }
        effective_tool = meta.tool_name;
    } else {
        /* Valid JSON object with no toolCall/tool_name -> Go PreToolUse Fast returns Allow(). */
        effective_tool = NULL;
    }

    int is_claude = meta.has_hook_event_name ||
                    env_equals_ci(L"AGY_DART_HOOK_PROTOCOL", L"claude-code") ||
                    (!meta.has_tool_call_obj && meta.has_tool_name);

    if (effective_tool != NULL && is_guarded_pre_tool(effective_tool)) {
        if (try_guarded_c_fastpath(&meta, is_claude)) {
            return 0;
        }
        return forward_to_go(argc, argv, needs_hook_verb, buf, total, 1);
    }

    emit_allow(is_claude);
    return 0;
}
