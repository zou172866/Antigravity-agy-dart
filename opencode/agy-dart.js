// OpenCode loads this module in its own runtime. All filtering, read tracking
// and checkpoints use the same installed Go binary as the two MCP servers.
import { execFile } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";

const bin = join(homedir(), ".agy-dart", "runtime", "bin", process.platform === "win32" ? "agy-dart.exe" : "agy-dart");

async function hook(event, payload) {
  try {
    const input = JSON.stringify(payload);
    if (Buffer.byteLength(input) > 1024 * 1024) return;
    const text = await new Promise((resolve) => {
      const child = execFile(bin, ["hook", event], {
        cwd: payload.cwd, windowsHide: true, timeout: 3000, maxBuffer: 128 * 1024,
      }, (err, stdout) => resolve(err ? "{}" : stdout));
      child.stdin.on("error", () => {});
      child.stdin.end(input);
    });
    return JSON.parse(text).hookSpecificOutput;
  } catch {
    // A missing or busy runtime must not interrupt the host.
  }
}

function request(event, input, directory) {
  const tool = event.tool === "shell" ? "bash" : event.tool;
  const args = { ...input };
  if (tool === "read") args.file_path = input.filePath ?? input.path;
  if (tool === "apply_patch") args.input = input.patchText ?? input.input;
  return {
    session_id: event.sessionID,
    cwd: event.directory || directory,
    // Some V2 hosts omit callID. Still stage reads until a success receipt,
    // so a cancelled or failed read never blocks the user's next attempt.
    tool_use_id: event.callID || event.toolCallID ||
      (tool === "read" ? JSON.stringify([args.file_path, args.offset, args.limit]) : undefined),
    tool_name: tool === "multiedit" ? "edit" : tool,
    tool_input: args,
  };
}

async function before(event, input, directory) {
  if (!input) return;
  // Local MCP transports need the host session to find its own checkpoints.
  const name = /^(?:mcp_+)?agy_dart_context_+ctx_(resume|index|execute|batch|search|stats)$/.exec(event.tool)?.[1];
  if (name) {
    const own = name === "resume" || (name === "search" && input.scope !== "all");
    if (!own && (name === "search" || (name === "stats" && input.sessionId))) return;
    if (event.sessionID) input.sessionId = event.sessionID;
    else delete input.sessionId;
    if (own || !input.cwd) input.cwd = event.directory || directory;
    return;
  }
  if (!event.sessionID || !["read", "shell", "bash", "pwsh"].includes(event.tool)) return;
  const result = await hook("pre-tool-use", request(event, input, directory));
  if (result?.permissionDecision === "deny") throw new Error(result.permissionDecisionReason || "agy-dart declined this tool call");
  for (const key of event.tool === "read" ? ["offset", "limit"] : ["command"]) {
    if (result?.updatedInput?.[key] !== undefined) input[key] = result.updatedInput[key];
  }
}

async function after(event, input, result, directory) {
  if (!event.sessionID || !input || event.cancelled || event.aborted) return;
  const failed = event.status === "error" || result?.isError || result?.error || result?.metadata?.error || result?.metadata?.exitCode > 0;
  if (failed && !["shell", "bash", "pwsh"].includes(event.tool)) return;
  if (!/^(?:read|bash|shell|pwsh|edit|write|multiedit|apply_patch|(?:mcp_+)?agy_dart_(?:fast_+(?:apply_edits|run_checks)|context_+ctx_resume))$/.test(event.tool)) return;
  const body = request(event, input, directory);
  body.tool_response = {
    is_error: !!failed,
    output: typeof result === "string" ? result : result?.output ?? result?.text,
    exitCode: result?.metadata?.exitCode ?? result?.metadata?.exit,
  };
  await hook("post-tool-use", body);
}

const resumeHint = "Keep user constraints and pending checks. Use agy_dart_context_ctx_resume for this session's saved checkpoint after compaction.";

export default {
  id: "agy-dart",
  async setup(ctx) {
    const dir = ctx.location?.directory || process.cwd();
    await ctx.tool.hook("execute.before", event => before(event, event.input, dir));
    await ctx.tool.hook("execute.after", event => after(event, event.input, event.result, dir));
    await ctx.session?.hook("compaction", event => {
      if (Array.isArray(event.system)) event.system.push({ type: "text", text: resumeHint });
    });
  },
  async server(ctx) {
    const dir = ctx.directory || ctx.worktree || process.cwd();
    return {
      "tool.execute.before": (event, output) => before(event, output.args, dir),
      "tool.execute.after": (event, output) => after(event, event.args, output, dir),
      "experimental.session.compacting": (_, output) => { output.context?.push(resumeHint); },
    };
  },
};
