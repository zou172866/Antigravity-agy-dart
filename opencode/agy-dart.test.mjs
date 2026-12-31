import assert from "node:assert/strict";
import test from "node:test";
import plugin from "./agy-dart.js";

test("OpenCode scopes recovery to the host session and preserves explicit public queries", async () => {
  const hooks = new Map();
  await plugin.setup({ location: { directory: "/active" }, tool: { hook: (name, fn) => hooks.set(name, fn) } });
  const legacy = await plugin.server({ directory: "/active" });
  for (const before of [
    (event) => hooks.get("execute.before")(event),
    (event) => legacy["tool.execute.before"](event, { args: event.input }),
  ]) {
    const input = { cwd: "/other", sessionId: "other" };
    await before({ tool: "agy_dart_context_ctx_resume", sessionID: "owner", input });
    assert.deepEqual(input, { cwd: "/active", sessionId: "owner" });
    await before({ tool: "agy_dart_context_ctx_resume", input });
    assert.equal(input.sessionId, undefined);
    for (const [tool, scope] of [["ctx_search", "all"], ["ctx_stats", undefined]]) {
      const query = { scope, sessionId: "all", cwd: "/workspace" };
      await before({ tool: "agy_dart_context_" + tool, sessionID: "owner", input: query });
      assert.deepEqual(query, { scope, sessionId: "all", cwd: "/workspace" });
    }
  }
});
