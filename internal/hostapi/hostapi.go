package hostapi

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"agy-dart/internal/identity"
	"agy-dart/internal/pathutil"
)

type ConversationMeta struct {
	ID                   identity.ConvID
	Title                string
	ProjectID            string
	ParentConversationID identity.ConvID
	RootConversationID   identity.ConvID
	IsBattleMode         bool
	IsSubagent           bool
	Archived             bool
	RunState             string
	IsRunning            bool
	IsCancelling         bool
	UpdateTime           string
}

type Summary struct {
	Found                bool
	Title                string
	Cwd                  string
	IsSubagent           bool
	Killed               bool
	Archived             bool
	ParentConversationID identity.ConvID
	NestingDepth         int
	AgentName            string
	LastUserInputMs      int64
}

type SendOptions struct {
	Title     string
	ProjectID string
}

type StartOptions struct {
	Model     string
	ProjectID string
}

type Conversations interface {
	Metadata(ctx context.Context, c identity.ConvID) (ConversationMeta, error)
	Summary(c identity.ConvID) (Summary, bool)
	Send(ctx context.Context, c identity.ConvID, msg string, o SendOptions) error
	Start(ctx context.Context, msg string, o StartOptions) (identity.ConvID, error)
}

type Options struct {
	LSAddress      string
	CSRFToken      string
	AgentAPIExe    string
	SummaryDBPath  pathutil.Abs
	AnnotationsDir pathutil.Abs
	BrainDirs      []pathutil.Abs
	HTTPTimeout    time.Duration
	CommandTimeout time.Duration
	HTTPClient     *http.Client
}

type client struct {
	opts    Options
	lru     *metaLRU
	backoff *endpointBackoff
}

func New(opts Options) Conversations {
	if opts.LSAddress == "" {
		opts.LSAddress = strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS"))
	}
	if opts.CSRFToken == "" {
		opts.CSRFToken = strings.TrimSpace(os.Getenv("ANTIGRAVITY_CSRF_TOKEN"))
	}
	if opts.AgentAPIExe == "" {
		opts.AgentAPIExe = strings.TrimSpace(os.Getenv("ANTIGRAVITY_AGENTAPI_EXE"))
	}
	if opts.HTTPTimeout <= 0 {
		opts.HTTPTimeout = defaultConversationAPITimeout
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = 15 * time.Second
	}
	return &client{
		opts:    opts,
		lru:     newMetaLRU(64),
		backoff: newEndpointBackoff(),
	}
}
