package contexttools

import (
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"

	"agy-dart/internal/handoff"
	"agy-dart/internal/security"
	"agy-dart/internal/stablejson"
	"agy-dart/internal/store"
	"agy-dart/internal/utf8cap"
)

// DSHInstructions processes only the host's bounded stdin snapshot. Never look
// up a session, persist a message, or pass host history through the MCP server.
func DSHInstructions(in io.Reader, out io.Writer) {
	var req struct {
		Args       searchArgs
		Messages   []string
		Incomplete bool
		Resume     map[string]any
	}
	if json.NewDecoder(io.LimitReader(in, 2<<20)).Decode(&req) != nil || req.Args.SessionID == "" {
		return
	}
	args := req.Args
	for i, msg := range req.Messages {
		req.Messages[i], _ = security.Redact(msg)
	}
	rec := handoff.ExtractUserConstraintsWithMeta(req.Messages, true)
	src := handoff.BuildInstructionSource(args.SessionID, rhWorkspaceKey(args.Cwd), rec.Rules, req.Incomplete || rec.Incomplete)
	src.SourceID = strings.Replace(src.SourceID, "user-instructions:", "user-instructions:dsh-", 1)

	// Reserve room for the host's content wrapper.
	const budget = 8200
	if payload := req.Resume; payload != nil {
		if payload["sessionId"] != args.SessionID || payload["userConstraints"] != nil || (len(rec.Rules) == 0 && !src.Incomplete) {
			return
		}
		var fields stablejson.Ordered
		for _, k := range slices.Sorted(maps.Keys(payload)) {
			fields = append(fields, stablejson.Field{Key: k, Value: payload[k]})
		}
		fields = appendInstructions(fields, src, rec.Rules, src.Incomplete)
		// Preserve host-specific fields unless the checkpoint actually needs fitting.
		if raw, err := fields.MarshalJSON(); err == nil && utf8cap.EscapedLen(string(raw)) <= budget {
			out.Write(raw)
			return
		}
		if cp := payload["sessionCheckpoint"]; cp != nil {
			var typed store.SessionCheckpoint
			if json.Unmarshal([]byte(marshalNoEscape(cp)), &typed) != nil {
				return
			}
			setField(&fields, "sessionCheckpoint", &typed)
			setField(&fields, "wireTruncated", true)
		}
		io.WriteString(out, newShedReply(fields).Fit(budget).Text)
		return
	}
	if args.SourceID != src.SourceID || args.Scope != "" && args.Scope != "session" {
		io.WriteString(out, `{"found":false,"hint":"Run ctx_resume again in the original session."}`)
		return
	}
	if args.Ord != nil {
		around := 0
		if args.ContextChunks != nil {
			around = *args.ContextChunks
		}
		win, _ := handoff.InstructionWindow(src, *args.Ord, around)
		io.WriteString(out, buildChunkWindowReply(&win, *args.Ord, args.ByteOffset).Fit(budget).Text)
		return
	}
	all := handoff.MatchInstructionSource(src, args.Queries, len(src.Chunks))
	offset, limit := 0, 5
	if args.Offset != nil {
		offset = min(len(all), max(0, *args.Offset))
	}
	if args.Limit != nil && *args.Limit > 0 {
		limit = *args.Limit
	}
	hits := all[offset : offset+min(limit, len(all)-offset)]
	fields := stablejson.Ordered{
		{Key: "totalMatches", Value: len(all)}, {Key: "returned", Value: len(hits)},
		{Key: "offset", Value: offset}, {Key: "hits", Value: hits},
	}
	io.WriteString(out, fitSearchPage(fields, hits, args.Queries, budget).Text)
}
