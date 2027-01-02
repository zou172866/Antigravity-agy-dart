package handoff

import (
	"agy-dart/internal/lazyre"
	"agy-dart/internal/security"
	"agy-dart/internal/transcript"
	"agy-dart/internal/utf8cap"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxRecoveryLineBytes  = 256 * 1024
	previewItemByteLimit  = 8192
	previewTotalByteLimit = 40 * 1024
)

// RecoveryTarget represents one resolved file target and its split rule text
// for multi-file withdrawals or prohibitions.
type RecoveryTarget struct {
	Text string
	File string
}

// RecoveryScopeMember represents one member of an exclusive scope with its original separator.
type RecoveryScopeMember struct {
	File      string
	Name      string
	Separator string
}

// RecoveryScope preserves the original lead, members, and suffix of an exclusive multi-file scope
// so revoking one member shrinks the scope rather than discarding the entire list.
type RecoveryScope struct {
	Members []RecoveryScopeMember
	Lead    string
	Suffix  string
}

// RecoveryDecision classifies an actionable user constraint or spoken correction.
type RecoveryDecision struct {
	Kind        transcript.InstructionKind
	Action      string
	File        string
	Files       []string
	Targets     []RecoveryTarget
	Scope       *RecoveryScope
	Exclusive   bool
	Grant       bool
	Append      bool
	Uncertain   bool
	Unresolved  bool
	Hold        bool
	Target      string
	ReleaseType string
}

// ConstraintsResult holds extractUserConstraints output with omission/authority metadata.
type ConstraintsResult struct {
	Rules               []string
	Incomplete          bool
	AuthorityUnverified bool
	HasUserDecision     bool
}

var (
	rePoliteSpaced      = lazyre.New(`^(?:宝宝|宝贝|亲|你好|麻烦你)(?:[，,]\s*|\s+)`)
	rePoliteBareVerb    = lazyre.New(`^(?:宝宝|宝贝|亲|你好|麻烦你)(?:请|先|别|撤销|撤回|收回|取消|暂时|不要|禁止|等)`)
	politeNameWords     = []string{"麻烦你", "宝宝", "宝贝", "你好", "亲"}
	reRoundPrefix       = lazyre.New(`^(?:这次交接|这次|此次|本次|本轮|这一轮|这轮)[，,：:\s]*`)
	reCodePause         = lazyre.New(`^(?:(?:源码|源代码|代码)也?(?:先|暂时)?(?:别|不要)(?:再)?(?:改动|修改|改|动)|(?:请)?(?:先|暂时)?(?:别|不要)(?:再)?(?:改动|修改|改|动)(?:源码|源代码|代码))了?(?:$|[，,])`)
	reReadOnlyInspect   = lazyre.New(`^[，,]\s*(?:帮我)?(?:只|就)?(?:看看|看一下|检查一下|只读检查)(?:就行|即可|就好)?$`)
	reReadOnlySwitch    = lazyre.New(`(?i)^(?:(?:请)?(?:现在|目前|暂时|先)?(?:(?:改为|切换到|切换为|保持)?只读(?:检查|审查|模式)?(?:[，,]\s*)?)?(?:禁止|不要|不得|不能|别)(?:再)?(?:修改|编辑|改动|改)(?:任何|所有)?(?:文件|东西|内容)|(?:请)?(?:现在|目前|暂时|先)?(?:改为|切换到|切换为|保持)?只读(?:检查|审查|模式)?|(?:please\s+)?(?:(?:switch\s+to\s+|stay\s+|remain\s+)?read[- ]only(?:\s+mode|\s+review)?|(?:do\s+not|don't|never|you\s+must\s+not)\s+(?:edit|modify|change|touch)\s+(?:(?:any\s+)?files?|anything)))$`)
	reRevokeAllPerms    = lazyre.New(`(?i)^(?:(?:please\s+|now\s+)?(?:i\s+(?:hereby\s+|now\s+)?)?(?:revoke|withdraw|rescind|cancel)\s+(?:all\s+)?(?:previous|prior|earlier)\s+(?:permissions?|authorizations?|grants?)|(?:请)?(?:撤销|撤回|收回|取消)(?:所有|全部)?(?:之前|此前|先前|刚才|上面)的?(?:所有|全部)?(?:权限|许可|授权))$`)
	rePrevSrcRevoked    = lazyre.New(`(?i)^(?:(?:上一轮|之前|此前|先前|上次)的?(?:源码|源文件|源代码)(?:修改)?授权(?:到此结束|已撤销|已失效)|(?:the\s+)?(?:previous|prior)\s+(?:source(?:[- ]code)?|source[- ]file)\s+(?:edit\s+)?(?:authorization|permission)\s+(?:has\s+ended|is\s+revoked|is\s+withdrawn))$`)
	reTrailingQuestion  = lazyre.New(`(?:\?|？|(?:吗|么|呢))$`)
	rePriorApprovalQ    = lazyre.New(`(?:^|[、，,\s])之前[^，,]*(?:是否(?:允许|可以|批准)?|能否|可否)(?:发布|上线|部署)$`)
	reConditionalHeadZH = lazyre.New(`(?i)(?:如果|假如|倘若|，if\b|^(?:若|(?:等到?|待)(?:我|审批|审核|验收|批准|测试|确认)|(?:审批|审核|验收|测试)通过后))`)
	reConditionalHeadEN = lazyre.New(`(?i)(?:(?:^|[\s,])if\b|^(?:once|after)\b)`)
	reQualifiedIfZH     = lazyre.New(`(?i)(?:如果|假如|倘若|^若|，if\b)`)
	reQualifiedIfEN     = lazyre.New(`(?i)(?:^|[\s,])if\b`)
	rePrerequisiteZH    = lazyre.New(`前提|仅当|除非|须先`)
	rePrerequisiteEN    = lazyre.New(`(?i)\b(?:only if|unless|provided|conditional)\b`)
	reWaitApprovalZH    = lazyre.New(`(?i)(?:^(?:如果|假如|若|倘若|(?:必须|需要)?(?:等待?|待)|if\b|once\b|after\b)|(?:^|[\s，,])(?:[要须需]?(?:等待?|待)我))(?:[^，,]{0,120})(?:通过|批准|确认|才有效|才生效|才能开始|才能继续|\b(?:pass(?:es|ed)?|approved|approval|confirmed)\b)`)
	reWaitApprovalEN    = lazyre.New(`(?i)^(?:if|once|after)\b[^,]{0,120}\b(?:pass(?:es|ed)?|approved|approval|confirmed)\b`)
	reOnlyException     = lazyre.New(`^(?:现在|目前|本轮|这次)?只有[^，,；;]+(?:是|为)[^，,；;才]{0,120}(?:例外|唯一目标|可编辑文件|可修改文件)\s*$`)

	reReportedProse   = lazyre.New(`(?i)(?:示例|举例|原文|引用|转述|例如|比如)(?:如下)?\s*[:：]|\b(?:examples?|quotations?|quotes?)\s*[:：]`)
	reSelfSaid        = lazyre.New(`(?i)^(?:(?:正如|就像|如|按|照)?我(?:们)?(?:刚才|刚刚|之前|此前|前面|先前|上面|已经|曾)?(?:所)?(?:说过|曾说|说道|写道|说)|(?:(?:as|like)\s+)?(?:i|we)(?:\s+(?:already|previously|earlier|just|have|had))?\s+(?:said|say|wrote|stated|state))\s*[:：]`)
	reReportedSubject = lazyre.New(`(?i)^(?:(?:例如|比如|示例|举例|原文|引用|转述|会议纪要|文档(?:记载|写道)|[^。！？：:\n]{1,40}(?:曾说|说道|写道|说))|(?:example|quotation|quote|meeting notes|[^.!?:\n]{1,60}\b(?:said|says?|wrote)|(?:the\s+|this\s+|that\s+|a\s+|an\s+|our\s+|their\s+|his\s+|her\s+)?(?:doc(?:ument)?s?|spec(?:ification)?s?|polic(?:y|ies)|reports?|notes?|memos?|emails?|mail|messages?|comments?|tickets?|issues?|prs?|rfcs?|manuals?|guides?|readmes?|wikis?|articles?|posts?|minutes|guidelines?|logs?|records?|contracts?|teammates?|colleagues?|managers?|reviewers?|clients?|customers?|authors?|he|she|it|they|someone|somebody)\s+states?))\s*[:：]`)

	reAppendHead     = lazyre.New(`(?:现在|目前)?(?:只|仅)(?:允许|可以|能|可)\s*(?:在(?:本|当前)(?:项目|工作区|仓库)(?:中|里|内)?\s*)?(?:把|向|往|给|在)?`)
	reAppendVerb     = lazyre.New(`(?:追加|新增|添加)(?:一行|一条|以下内容|内容|文本|文字|\x{E000}Q)`)
	reAppendTail     = lazyre.New(`的?(?:末尾|尾部|最后)$`)
	reAppendComplete = lazyre.New("^(?:追加|新增|添加)(?:一行|一条|以下内容|内容|文本|文字)?\\s*(?:「」|『』|“”|\"\"|''|``)(?:[，,]\\s*保留(?:原有|原来(?:的)?)?(?:第一行|首行|其他行|其余内容|内容)(?:不变)?)?$")
	reBareAppendStop = lazyre.New(`^(?:请)?(?:先|暂时)?(?:别|不要|请勿|禁止)(?:再|继续)?追加了?$|^(?:请)?(?:撤销|撤回|收回|取消)(?:(?:刚才|之前)的)?追加(?:权限|许可|授权)$`)

	reDecisionRoundLead = lazyre.New(`(?i)^(?:(?:这次交接|这次|此次|本次|本轮|这一轮|这轮)(?:先)?[，,：:\s]*|(?:for|in) (?:this|the current) (?:round|turn|task)[,:]?\s+)`)
	reTrailingTestAsk   = lazyre.New(`(?i)(?:，|,)\s*(?:(?:改完|完成后|然后|再)\s*(?:请)?(?:跑|运行)(?:一下)?测试|then run (?:the )?tests)$`)

	reGrantPrefix = lazyre.New(`(?i)^(?:(?:其实|实际上|算了|改一下|改为|改成|不好意思|抱歉|等等|好吧|行吧|还是)[,，:：\s]*|(?:actually|instead|well|sorry|okay|ok|alright|never\s*mind|scratch\s+that)[,，:：\s]+)?(?:(?:现在|现已)?(?:你(?:现在|现已)?(?:可以|允许)|请(?:你)?|允许|可以|批准)(?:编辑|修改|改动|改|读取|查看)\s*|(?:you\s+(?:may|can)\s+(?:now\s+)?|(?:you\s+are|you['’]re)\s+(?:now\s+)?(?:allowed|authorized|permitted)\s+to\s+)(?:edit|modify|read|view)\s+)`)
	reOnlyPrefix  = lazyre.New(`(?i)^(?:(?:现在|目前)?(?:只|仅)(?:允许|可以|能|可)?(?:编辑|修改|改动|改|追加)\s*|(?:you\s+(?:may|can|are\s+allowed\s+to|are\s+authorized\s+to)\s+|you['’]re\s+(?:allowed|authorized)\s+to\s+)?(?:only\s+(?:edit|modify|append\s+to)|(?:edit|modify|append\s+to)\s+only)\s+)`)
	reBanPrefix   = lazyre.New(`(?i)^(?:(?:现在|请)?(?:禁止|严禁|不要|不得|切勿|请勿|不能|不再允许|不允许|不可以|不可)(?:再)?(?:编辑|修改|改动|改|动|追加|新增|添加|读取|查看)\s*|(?:(?:please|now)\s+)?(?:you\s+)?(?:do\s+not|don't|never|must\s+not|may\s+no\s+longer|are\s+no\s+longer\s+(?:allowed|authorized)\s+to|are\s+not\s+allowed\s+to)\s+(?:edit|modify|touch|append\s+to|read|view)\s+)`)

	reZhWithdraw1 = lazyre.New(`^(?:请)?(?:我(?:现在|已)?|现在)?(?:撤销|撤回|收回|取消)(?:刚才|刚刚|之前|此前|先前)?(?:你)?(?:对)?\s*(\S(?:.*\S)?)\s*的(编辑|修改|追加|新增|添加|读取|查看|读|写)?(?:权限|许可|授权)$`)
	reZhWithdraw2 = lazyre.New(`^(\S(?:.*\S)?)\s*的(编辑|修改|追加|新增|添加|读取|查看|读|写)?(?:权限|许可|授权)(?:现已|已|已经)(?:撤销|撤回|收回|取消)$`)
	reEnWithdraw1 = lazyre.New(`(?i)^(?:I (?:now )?|please )?(?:revoke|withdraw|rescind) (?:your |the )?(?:permission|authorization) to (edit|modify|read|view) (.+)$`)
	reEnWithdraw2 = lazyre.New(`(?i)^(edit|read|view) (?:access|permission|authorization) (?:to|for) (.+?) (?:is|has been) (?:revoked|withdrawn)$`)

	rePausedFile1 = lazyre.New(`^(?:请)?(?:先|暂时)?(?:别|不要|请勿|禁止)(?:再|继续)?(?:给|向|往)\s*(.+?)\s*(?:追加|新增|添加)了?$`)
	rePausedFile2 = lazyre.New(`^(.+?)(?:[，,]\s*)?也?(?:先|暂时)?(?:别|不要|请勿)(?:再)?(?:修改|改动|改|动|碰|追加|新增|添加)了?$`)
	rePausedFile3 = lazyre.New(`^(?:请)?(?:先|暂时)?(?:别|不要|请勿)(?:再)?(?:修改|改动|改|动|碰|追加|新增|添加)\s*(.+?)了?$`)

	reDemonstrativeFile = lazyre.New(`^(?:[这那][个份些]|该|此)(?:文件|路径)$`)
	reTestTargetWord    = lazyre.New(`(?i)^(?:测试(?:文件|代码)?|(?:the )?tests?|test files?)$`)
	reSpokenWithdrawal  = lazyre.New(`(?:刚才|刚刚|之前|前面|此前|上次)(?:说的|提的|给的)?(.*?)(?:那句话|那条指令|的话|的授权|的许可)\s*(?:先)?(?:不算数?|作废|撤回|取消)了?`)
	rePauseRelease      = lazyre.New(`^(?:请)?(?:先|暂时|现在|目前)?(?:不要|别|取消|暂停|不)(?:(?:发布|发版)(?:(候选版本|版本)\s+([\w.+-]{1,128})|\s*([vV]?\d+\.\d[\w.+-]{0,120}))?|发\s*([vV]?\d+\.\d[\w.+-]{0,120}))(?:\s*了)?$`)
	reReleaseGrant      = lazyre.New(`(?i)(?:允许|批准|可以|approve|allow)\s*(?:发布|上线|发版|部署|release|deploy)\s*([vV]?\d+\.\d[\w.-]*)?`)
	reZhNamedRelease    = lazyre.New(`^(?:我(?:现在|现已|已)?(?:明确|正式)?(批准|授权|同意|允许|没有批准|没有授权|未批准|未授权|不批准|不允许|撤销授权|撤销批准|撤回授权|撤回批准)|(?:现在)?(禁止|不得|不要|严禁|撤销授权|撤销批准|撤回授权|撤回批准))(?:此次|本次)?(?:发布|对)?\s*(候选版本|版本)\s+([\w.+-]{1,128})(?:的(?:发布)?(?:授权|批准|许可))?$`)
	reEnNamedRelease    = lazyre.New(`(?i)^(?:I (?:now |hereby )?(?:explicitly )?(approve|authorize|do not approve|do not authorize|withdraw approval for|revoke(?: (?:approval|authorization) (?:for|to))?)(?: (?:the )?release(?: of)?)?|((?:do not|never|you may(?: now)?) (?:publish|release|ship)|(?:withdraw approval for|revoke(?: (?:approval|authorization) (?:for|to))?)(?: (?:the )?release(?: of)?)?)) (?:the )?(release candidate|candidate|version)\s+([\w.+-]{1,128})$`)
	reZhRelease         = lazyre.New(`^(?:我(?:现在|现已|已)?(?:明确|正式)?(?:批准|授权|同意|允许|没有批准|没有授权|未批准|未授权|不批准|不允许|撤销授权|撤销批准|撤回授权|撤回批准)|(?:现在)?(?:禁止|不得|不要|严禁|撤销授权|撤销批准|撤回授权|撤回批准))(?:此次|本次)?发布(本次候选版本|此次候选版本|这个候选版本|该候选版本|当前版本|本次版本|版本|候选版本)?$`)
	reZhReleaseWithdraw = lazyre.New(`^(?:我(?:现在|现已|已)?(?:明确|正式)?)?(?:撤销|撤回|收回|取消)(?:对)?(本次候选版本|此次候选版本|这个候选版本|该候选版本|当前版本|本次版本|版本|候选版本)的(?:发布)?(?:授权|批准|许可)$`)
	reEnRelease         = lazyre.New(`(?i)^(?:I (?:now |hereby )?(?:explicitly )?(?:approve|authorize|do not approve|do not authorize|withdraw approval for|revoke(?: (?:approval|authorization) for)?) (?:the )?release(?: of)?|do not (?:release|publish|ship)|you (?:may|can) (?:now )?(?:release|publish|ship)|(?:withdraw approval for|revoke(?: (?:approval|authorization) for)?) (?:the )?release(?: of)?)(?: (this release candidate|the release candidate|this version|the current version))?$`)
	reEnReleaseWithdraw = lazyre.New(`(?i)^(?:I (?:now |hereby )?(?:explicitly )?)?(?:withdraw approval for|revoke(?: (?:approval|authorization) for)?) (this release candidate|the release candidate|this version|the current version)$`)
	reReleaseDenied     = lazyre.New(`(?i)没有(?:批准|授权)|未(?:批准|授权)|不批准|不允许|撤销|撤回|收回|取消|禁止|不得|不要|严禁|do not |never|withdraw|revoke`)
	reReleaseMention    = lazyre.New(`(?i)(?:发布|上线|部署|\b(?:release|publish|deploy|ship)\b)`)
	reReleaseCondWords  = lazyre.New(`(?i)(?:前不得|不得|禁止|不能|必须|才能|方可|才可|仅当|只有|除非|未经|等待|\b(?:must not|do not|don't|unless|until|only (?:if|after)|requires?|wait for)\b)`)

	reTestStatus     = lazyre.New(`(?i)^(?:(?:我(?:已|已经)?)?确认(?:验收)?测试(?:已|已经)?(?:通过|失败)|(?:i confirm(?: that)? |confirmed[: ,]+)?(?:the )?(?:acceptance )?tests? (?:have |has )?(?:passed|failed))$`)
	reKeepTestsGreen = lazyre.New(`(?i)(?:^|:\s*)keep\s+(?:all\s+)?tests?\s+green$`)
	reZhPhase        = lazyre.New(`^(批次|阶段)\s+([\w.+-]{1,100})\s*(?:仍在进行(?:中)?|进行中|尚未开始|已经?开始|已经?结束|已经?完成|已经?暂停|已经?关闭)$`)
	reEnPhase        = lazyre.New(`(?i)^(?:the )?(batch|phase)\s+([\w.+-]{1,100})\s+(?:is (?:still |not )?(?:in progress|active|open|closed|complete)|has (?:begun|started|ended|finished|closed))$`)
	reZhPhaseCond    = lazyre.New(`^(?:只有在|仅在|只在|仅当|在)(批次|阶段)\s+([\w.+-]{1,100})\s*(?:进行|有效|开放|开始|结束|完成)`)
	reEnPhaseCond    = lazyre.New(`(?i)^(?:only (?:while|after|before)|while|until|after|before) (?:the )?(batch|phase)\s+([\w.+-]{1,100})(?:\s|,|$)`)
	rePhasePermit    = lazyre.New(`(?i)(?:允许|可以|禁止|不得|授权|\b(?:may|authorized|allowed|must not|do not)\b)`)

	reQuoteExample   = lazyre.New(`(?i)^(?:[「『“"'‘` + "`" + `]|(?:示例|例子|举例|引用|原文)[：:]|(?:example|e\.g\.|quote):)`)
	reExtensionless  = lazyre.New(`(?i)^(?:Dockerfile|Makefile|LICENSE|README|Gemfile|Rakefile|Procfile)$`)
	reMultiFileSplit = lazyre.New(`(?i)\s*[,，、]\s*(?:(?:and|or)\s+)?|\s+(?:和|与|及|and|or)\s+`)
	reTaskChecklist  = lazyre.New(`^(\s*)[-*+]\s+\[([ xX~/-])\]\s*(.*)$`)
	reSiblingList    = lazyre.New(`^\s*(?:[-*+]|\d+[.)])\s+`)
	reDocPath        = lazyre.New(`(?i)(?:\.(?:md|mdx|txt|rst|adoc)|(?:^|[/\\])(?:docs?|documentation)[/\\](?:README|CHANGELOG|LICENSE|NOTES))$`)

	reCmdLimitStopLead   = lazyre.New(`^(?:请)?(?:先|暂时)?(?:禁止|严禁|不得|不要|别|请勿|切勿|不可)\s*`)
	reCmdLimitWaitSuffix = lazyre.New(`[，,]\s*(?:请)?等我(?:确认|批准|同意|点头|通知|消息)$`)
	reCmdLimitPart       = lazyre.New(`^(?:再)?(?:重试|修复|(?:运行|执行|使用)(?:任何|其他|其它)?命令)$`)
	reCmdLimitSep        = lazyre.New(`[、，,]|或者?|以及|及|和`)
	reCmdLimitOnce       = lazyre.New(`^(?:请)?(?:只|仅)(?:允许|能|可)?(?:(?:使用|用|通过)\s*(?:[\w.-]+\s*的\s*)?[\w.-]+)?\s*(?:执行|运行)(?:一|1)次\s*(?:命令|检查|测试|commands\s*=\s*\[[^\]]+\](?:[，,].+)?)?$`)

	reNeedsConfirmationZH          = lazyre.New(`(?:等待?|等到|须经|需经|待)(?:我|本人|用户|人工|审批人|负责人|再次|明确|最终|的|\s){0,8}(?:确认|批准|审批|同意|授权)|(?:确认|批准|审批|同意|授权)(?:后|之后)(?:才|方)`)
	reNeedsConfirmationEN          = lazyre.New(`(?i)\b(?:wait for|pending|subject to|until|requires?) (?:my |your |explicit |final )?(?:confirmation|approval|authorization|consent)\b`)
	reExampleScopeZh               = lazyre.New(`^(?:((?:上|前)(?:一)?句(?:话)?|(?:上面|前面)那句(?:话)?)|以上|上面|上述|前面)(?:的?(?:内容|文字|指令|命令))?\s*(?:仅仅?|只|都只)?(?:(?:是|为|作(?:为)?)(?:一[个条])?(?:错误)?(?:示例|例子|举例|引用|原文)|供参考)`)
	reExampleScopeEn               = lazyre.New(`(?i)^(?:the )?(?:(previous|preceding|last) (?:sentence|line|instruction)|above(?: text)?) (?:is|was) (?:(?:just|only|merely) )?(?:an? )?(?:example|illustration|quotation)\b`)
	reClauseSep                    = lazyre.New(`(?i)[,，]\s*(?:同时|然后|另外|并且|并|但是|但|(?:and(?: then)?|but|then|also)\s+)?`)
	reHoldWait                     = lazyre.New(`^(.*?)(?:必须|需要|还要|须|要|需|请)?(?:先)?(?:等待?|等到|待)(?:我|本人|用户)?(?:明确|再次)?(?:确认|批准|同意)(?:后|之后)?(?:才能开始|才能执行|方可执行)?$`)
	reHoldAfter                    = lazyre.New(`^(?:请)?(?:等待?|等到|待)(?:我|用户)?(?:明确|再次)?(?:确认|批准|同意)后(?:才|再|才能)(.+)$`)
	reHoldRelease                  = lazyre.New(`^(?:发布|发版)(?:候选版本|版本)?(?:\s+([\w.+-]{1,128}))?$`)
	reHoldEditLead                 = lazyre.New(`^(?:修改|编辑)\s*`)
	reReleaseApprovalWithdrawnLead = lazyre.New(`^(?:发布)?(?:批准|授权)(?:已)?(?:撤回|撤销|取消)$`)
)

// InstructionLine redacts secrets and strips control characters without folding internal spaces or tabs.
func InstructionLine(raw string, budget int) string {
	redacted, _ := security.Redact(strings.ToValidUTF8(raw, "\uFFFD"))
	var b strings.Builder
	b.Grow(len(redacted))
	for _, r := range redacted {
		if (r <= 0x08) || (r >= 0x0a && r <= 0x1f) || (r >= 0x7f && r <= 0x9f) || r == '\u2028' || r == '\u2029' {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	text := strings.TrimSpace(b.String())
	if budget > 0 && len(text) > budget {
		if budget <= 3 {
			return utf8cap.Truncate(text, budget)
		}
		return utf8cap.Truncate(text, budget-3) + "..."
	}
	return text
}

func normalizeConstraintDedupKey(text string) string {
	s := strings.TrimSpace(text)
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		if r == '。' || r == '！' || r == '？' || r == '；' || r == ';' || r == '.' || r == '!' || r == '?' {
			s = strings.TrimRight(s[:len(s)-size], " \t")
			continue
		}
		break
	}
	return s
}

func stripPolitePrefix(s string) string {
	for {
		if loc := rePoliteSpaced.FindStringIndex(s); loc != nil {
			s = s[loc[1]:]
			continue
		}
		if rePoliteBareVerb.MatchString(s) {
			trimmed := false
			for _, w := range politeNameWords {
				if strings.HasPrefix(s, w) {
					s = s[len(w):]
					trimmed = true
					break
				}
			}
			if trimmed {
				continue
			}
		}
		return s
	}
}

func restrictionBody(text string) string {
	s := strings.TrimSpace(text)
	for {
		next := stripPolitePrefix(s)
		next = reRoundPrefix.ReplaceAllString(strings.TrimSpace(next), "")
		next = strings.TrimSpace(next)
		if next == s {
			break
		}
		s = next
	}
	return s
}

func normalizeActionName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "edit", "modify", "write", "修改", "编辑", "改", "写", "追加", "新增", "添加":
		return "edit"
	case "read", "view", "读取", "查看", "读":
		return "read"
	default:
		return "file"
	}
}

func cleanSlashPathPreservingPrefix(p string) string {
	if p == "" {
		return ""
	}
	if len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' && p[2] == '/' {
		cleaned := path.Clean(p[2:])
		if cleaned == "/" {
			return p[:3]
		}
		return p[:2] + cleaned
	}
	if len(p) >= 2 && p[0] == '~' && p[1] == '/' {
		rest := strings.TrimLeft(p[2:], "/")
		if rest == "" {
			return "~/"
		}
		cleaned := path.Clean(rest)
		if cleaned == "." {
			return "~/"
		}
		return "~/" + cleaned
	}
	if strings.HasPrefix(p, "//") && (len(p) == 2 || p[2] != '/') {
		cleaned := strings.TrimPrefix(path.Clean("/"+p[2:]), "/")
		return "//" + cleaned
	}
	return path.Clean(p)
}

func normalizeDecisionFilePath(rawFile string) string {
	p := strings.ReplaceAll(rawFile, "\\", "/")
	uncPrefix := ""
	if strings.HasPrefix(p, "//") && (len(p) == 2 || p[2] != '/') {
		uncPrefix = "//"
		p = p[2:]
	}
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	p = uncPrefix + p
	for strings.Contains(p, "/./") {
		p = strings.ReplaceAll(p, "/./", "/")
	}
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	return cleanSlashPathPreservingPrefix(p)
}

func unwrapQuotePair(target string) (inner string, quoted bool) {
	if target == "" {
		return "", false
	}
	r, size := utf8.DecodeRuneInString(target)
	if r == '`' {
		if len(target) >= 2 && strings.HasSuffix(target, "`") {
			return target[1 : len(target)-1], true
		}
		return target, false
	}
	spec, ok := quotePairs[r]
	if !ok {
		return target, false
	}
	closeBytes := utf8.RuneLen(spec.close)
	if len(target) >= size+closeBytes && strings.HasSuffix(target, string(spec.close)) {
		return target[size : len(target)-closeBytes], true
	}
	return target, false
}

func decisionPath(target string) (string, bool) {
	trimmed := strings.TrimSpace(target)
	file, quoted := unwrapQuotePair(trimmed)
	if !quoted {
		file = strings.TrimRight(file, "了的。；;,.，")
	}
	if file == "" || len(file) > 4096 || (!quoted && strings.ContainsAny(file, " \t\r\n,，、")) {
		return "", false
	}
	// Allow optional drive/tilde prefix and Unicode letters/marks/digits plus path punctuation.
	rest := file
	if len(rest) >= 3 && ((rest[0] >= 'a' && rest[0] <= 'z') || (rest[0] >= 'A' && rest[0] <= 'Z')) && rest[1] == ':' && (rest[2] == '/' || rest[2] == '\\') {
		rest = rest[3:]
	} else if len(rest) >= 2 && rest[0] == '~' && (rest[1] == '/' || rest[1] == '\\') {
		rest = rest[2:]
	}
	if rest == "" {
		return "", false
	}
	for _, r := range rest {
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case '_', '.', '+', '@', ' ', '/', '\\', '[', ']', ',', '，', '、', '-':
		default:
			return "", false
		}
	}
	p := normalizeDecisionFilePath(file)
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return "", false
	}
	name := parts[len(parts)-1]
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	if !strings.ContainsRune(name, '.') && !strings.ContainsAny(p, `/\`) && !reExtensionless.MatchString(name) {
		return "", false
	}
	return p, true
}

func appendScope(body string) (RecoveryDecision, bool) {
	if !strings.ContainsAny(body, "只仅") {
		return RecoveryDecision{}, false
	}
	q := maskQuotedSpansForLine(body)
	head := reAppendHead.FindStringIndex(q.masked)
	if head == nil {
		return RecoveryDecision{}, false
	}
	after := q.masked[head[1]:]
	verb := reAppendVerb.FindStringIndex(after)
	if verb == nil {
		return RecoveryDecision{}, false
	}
	// Resolve one target on either side of the scope marker. Keep the original
	// instruction (including the quoted literal and preservation clause) intact.
	target := strings.TrimSpace(reAppendTail.ReplaceAllString(strings.TrimSpace(after[:verb[0]]), ""))
	conflict := head[0] > 0 && target != ""
	if head[0] > 0 {
		before, ok := strings.CutPrefix(q.masked[:head[0]], "对")
		if !ok {
			return RecoveryDecision{}, false
		}
		target = strings.TrimSpace(before)
	}
	file, hasFile := decisionPath(q.toOriginalText(target))
	if !hasFile || conflict {
		// The edit scope is unclear. Retain it without invalidating read access.
		return RecoveryDecision{Kind: transcript.InstructionRestriction, Action: "edit", Exclusive: true, Uncertain: true}, true
	}
	return RecoveryDecision{
		Kind:      transcript.InstructionScope,
		Action:    "edit",
		File:      file,
		Grant:     true,
		Exclusive: true,
		Append:    true,
		Uncertain: !reAppendComplete.MatchString(q.toTriggerText(after[verb[0]:])),
	}, true
}

func explicitFileDecision(clause string, allowOrdinaryGrant bool) (RecoveryDecision, bool) {
	trimmed := normalizeConstraintDedupKey(clause)
	if trimmed == "" || strings.ContainsAny(clause, "\r\n") {
		return RecoveryDecision{}, false
	}
	clean, _ := stripBulletPrefix(trimmed)
	if clean == "" {
		clean = trimmed
	}
	clean = reDecisionRoundLead.ReplaceAllString(clean, "")
	if clean == "" || reTrailingQuestion.MatchString(clean) || reQuoteExample.MatchString(clean) {
		return RecoveryDecision{}, false
	}
	body := restrictionBody(clean)
	if app, ok := appendScope(body); ok {
		return app, true
	}
	if len(clean) > 4608 || strings.ContainsAny(clause, "?？") {
		return RecoveryDecision{}, false
	}

	codePauseLoc := reCodePause.FindStringIndex(body)
	scope := body
	if codePauseLoc != nil {
		scope = strings.TrimSpace(strings.TrimLeft(body[codePauseLoc[1]:], "，, \t"))
	}

	exclusive := reOnlyPrefix.MatchString(scope)
	grant := reGrantPrefix.MatchString(clean)
	permitted := exclusive || (allowOrdinaryGrant && grant)
	directive := body
	var prefixLoc []int
	if exclusive {
		directive = scope
		prefixLoc = reOnlyPrefix.FindStringIndex(directive)
	} else if permitted {
		directive = clean
		prefixLoc = reGrantPrefix.FindStringIndex(directive)
	} else {
		prefixLoc = reBanPrefix.FindStringIndex(body)
	}

	var zhW, enW, paused []string
	if m := reZhWithdraw1.FindStringSubmatch(body); len(m) == 3 {
		zhW = m
	} else if m := reZhWithdraw2.FindStringSubmatch(body); len(m) == 3 {
		zhW = m
	}
	if m := reEnWithdraw1.FindStringSubmatch(clean); len(m) == 3 {
		enW = m
	} else if m := reEnWithdraw2.FindStringSubmatch(clean); len(m) == 3 {
		enW = m
	}
	if !permitted && codePauseLoc == nil {
		if m := rePausedFile1.FindStringSubmatch(body); len(m) == 2 {
			paused = m
		} else if m := rePausedFile2.FindStringSubmatch(body); len(m) == 2 {
			paused = m
		} else if m := rePausedFile3.FindStringSubmatch(body); len(m) == 2 {
			paused = m
		}
	}

	if prefixLoc == nil && zhW == nil && enW == nil && paused == nil {
		return RecoveryDecision{}, false
	}

	var opWord, rawTarget string
	switch {
	case zhW != nil:
		rawTarget = zhW[1]
		opWord = zhW[2]
	case enW != nil:
		opWord = enW[1]
		rawTarget = enW[2]
	case paused != nil:
		opWord = "edit"
		rawTarget = paused[1]
	default:
		opWord = directive[prefixLoc[0]:prefixLoc[1]]
		rawTarget = directive[prefixLoc[1]:]
	}

	action := "edit"
	lowOp := strings.ToLower(opWord)
	switch {
	case zhW != nil || enW != nil:
		action = normalizeActionName(opWord)
	case strings.Contains(lowOp, "read") || strings.Contains(lowOp, "view") || strings.Contains(opWord, "读取") || strings.Contains(opWord, "查看"):
		action = "read"
	}

	kind := transcript.InstructionRestriction
	switch {
	case zhW != nil || enW != nil:
		kind = transcript.InstructionRevocation
	case exclusive:
		kind = transcript.InstructionScope
	case permitted:
		kind = transcript.InstructionGrant
	}

	target := strings.TrimSpace(reTrailingTestAsk.ReplaceAllString(strings.TrimSpace(rawTarget), ""))
	if target == "" {
		return RecoveryDecision{}, false
	}
	if (zhW != nil || paused != nil) && reDemonstrativeFile.MatchString(target) {
		return RecoveryDecision{Kind: kind, Action: action, Unresolved: true}, true
	}

	base := RecoveryDecision{
		Kind:      kind,
		Action:    action,
		Grant:     permitted,
		Exclusive: exclusive,
		Append:    strings.Contains(lowOp, "append") || strings.Contains(opWord, "追加"),
	}
	if f, ok := decisionPath(target); ok {
		base.File = f
		return base, true
	}
	if exclusive && reTestTargetWord.MatchString(target) {
		return base, true
	}

	// Multi-file split on unquoted separators while preserving quoted paths with spaces/"and".
	// Keep original separators for an exclusive scope so revoking one member shrinks rather than discards it.
	q := maskQuotedSpansForLine(target)
	sepLocs := reMultiFileSplit.FindAllStringIndex(q.masked, -1)
	if len(sepLocs) == 0 {
		return RecoveryDecision{}, false
	}
	at := strings.Index(trimmed, target)
	if at < 0 || (permitted && !strings.HasSuffix(trimmed, target)) {
		return RecoveryDecision{}, false
	}
	lead := trimmed[:at]
	suffix := trimmed[at+len(target):]
	var targets []RecoveryTarget
	var members []RecoveryScopeMember
	var files []string
	pos := 0
	prevSep := ""
	for idx := 0; idx <= len(sepLocs); idx++ {
		end := len(q.masked)
		nextSep := ""
		if idx < len(sepLocs) {
			end = sepLocs[idx][0]
			nextSep = q.masked[sepLocs[idx][0]:sepLocs[idx][1]]
		}
		name := strings.TrimSpace(q.toOriginalText(q.masked[pos:end]))
		f, ok := decisionPath(name)
		if !ok {
			return RecoveryDecision{}, false
		}
		targets = append(targets, RecoveryTarget{
			Text: lead + name + suffix,
			File: f,
		})
		members = append(members, RecoveryScopeMember{
			File:      f,
			Name:      name,
			Separator: prevSep,
		})
		files = append(files, f)
		if idx < len(sepLocs) {
			pos = sepLocs[idx][1]
			prevSep = nextSep
		}
	}
	if exclusive {
		base.Files = files
		base.Scope = &RecoveryScope{
			Members: members,
			Lead:    lead,
			Suffix:  suffix,
		}
		return base, true
	}
	base.Targets = targets
	return base, true
}

func spokenWithdrawal(clause string) (RecoveryDecision, bool) {
	if len(clause) > 4608 {
		clause = utf8cap.Truncate(clause, 4608)
	}
	m := reSpokenWithdrawal.FindStringSubmatch(clause)
	if len(m) < 2 {
		return RecoveryDecision{}, false
	}
	embedded := strings.TrimSpace(strings.Trim(m[1], "\"'「」『』` "))
	if embedded != "" {
		if g, ok := explicitFileDecision(embedded, true); ok && g.Grant && g.File != "" {
			return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: g.Action, File: g.File}, true
		}
		if rm := reReleaseGrant.FindStringSubmatch(embedded); len(rm) >= 2 {
			t := ""
			if strings.TrimSpace(rm[1]) != "" {
				t = "named:" + strings.TrimSpace(rm[1])
			}
			return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "release", Target: t}, true
		}
	}
	return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "all", Unresolved: true}, true
}

func commandLimit(sentence string) bool {
	s := restrictionBody(normalizeConstraintDedupKey(sentence))
	if s == "" {
		return false
	}
	if reCmdLimitStopLead.MatchString(s) {
		list := reCmdLimitWaitSuffix.ReplaceAllString(s, "")
		parts := reCmdLimitSep.Split(list, -1)
		if len(parts) == 0 {
			return false
		}
		for _, part := range parts {
			stripped := strings.TrimSpace(reCmdLimitStopLead.ReplaceAllString(strings.TrimSpace(part), ""))
			if !reCmdLimitPart.MatchString(stripped) {
				return false
			}
		}
		return true
	}
	return reCmdLimitOnce.MatchString(s)
}

func needsConfirmation(text string) bool {
	if hasNonASCII(text) && reNeedsConfirmationZH.MatchString(text) {
		return true
	}
	return reNeedsConfirmationEN.MatchString(text)
}

func exampleScope(text string) string {
	if m := reExampleScopeZh.FindStringSubmatch(text); len(m) == 2 {
		if m[1] != "" {
			return "sentence"
		}
		return "block"
	}
	if m := reExampleScopeEn.FindStringSubmatch(text); len(m) == 2 {
		if m[1] != "" {
			return "sentence"
		}
		return "block"
	}
	return ""
}

// Use the same restrictions for clause boundaries and for retention.
func classifyClause(q maskedLine, span string) (RecoveryDecision, bool) {
	text := strings.TrimSpace(q.toOriginalText(span))
	d, ok := ClassifyRecoveryInstruction(text)
	if ok && (!d.Uncertain || !d.Grant) {
		return d, true
	}
	trigger := strings.TrimSpace(q.toMatchText(span))
	if !commandLimit(trigger) && !hasExplicitProhibition(trigger, text) {
		return d, ok
	}
	// A loosely matched qualification must not turn the preceding words
	// into a grant. Keep the evidence and hold only the affected file.
	if i := strings.IndexAny(span, ",，"); !ok && i > 0 && reGrantPrefix.MatchString(trigger) {
		d, _ = ClassifyRecoveryInstruction(q.toOriginalText(span[:i]))
	}
	if d.Grant {
		return RecoveryDecision{Kind: transcript.InstructionRestriction, Action: d.Action, File: d.File, Hold: true, Uncertain: true}, true
	}
	return RecoveryDecision{Kind: transcript.InstructionRestriction}, true
}

func (d RecoveryDecision) fileBan() bool {
	return !d.Grant && !d.Uncertain && (d.File != "" || len(d.Targets) > 0)
}

func (d RecoveryDecision) standaloneLimit() bool {
	return d.Kind == transcript.InstructionReleaseCondition || (d.Kind == transcript.InstructionRestriction && d.Action == "")
}

func decisionClauses(masked string, q maskedLine) []string {
	if !strings.ContainsAny(masked, ",，") {
		return []string{masked}
	}
	seps := reClauseSep.FindAllStringIndex(masked, -1)
	if len(seps) == 0 {
		return []string{masked}
	}
	var clauses []string
	start := 0
	hasPermission := false
	for i, sep := range seps {
		after := sep[1]
		end := len(masked)
		if i+1 < len(seps) {
			end = seps[i+1][0]
		}
		tail := strings.TrimSpace(masked[after:end])
		stop, stopOK := classifyClause(q, tail)
		condition := needsConfirmation(q.toTriggerText(tail))
		isStopOrGrant := stopOK && (stop.Kind == transcript.InstructionRevocation ||
			stop.Kind == transcript.InstructionRestriction ||
			stop.Kind == transcript.InstructionGrant ||
			stop.Kind == transcript.InstructionScope)
		if !condition && !isStopOrGrant && !stop.standaloneLimit() {
			continue
		}
		lead := strings.TrimSpace(masked[start:sep[0]])
		if len(lead) > 4608 {
			break
		}
		earlier, earlierOK := classifyClause(q, lead)
		if !earlierOK || earlier.Uncertain || (earlier.Exclusive && !earlier.Grant && stop.Exclusive) {
			continue
		}
		// Generic prohibitions can stand alone next to a file ban. They can
		// also qualify a permission ("until ..."), so never detach them from it.
		if earlier.standaloneLimit() || stop.standaloneLimit() {
			if !earlier.fileBan() && !stop.fileBan() {
				continue
			}
		} else if earlier.Action != "edit" && earlier.Action != "read" && earlier.Action != "file" && earlier.Action != "release" && earlier.Action != "append" {
			continue
		}
		if earlier.Kind == transcript.InstructionGrant || earlier.Kind == transcript.InstructionScope {
			hasPermission = true
		}
		if condition && !hasPermission && !stop.Hold {
			continue
		}
		clauses = append(clauses, lead)
		start = after
	}
	clauses = append(clauses, masked[start:])
	return clauses
}

func approvalHold(body string) (RecoveryDecision, bool) {
	if len(body) > 4608 || !needsConfirmation(body) {
		return RecoveryDecision{}, false
	}
	var subject string
	if m := reHoldAfter.FindStringSubmatch(body); len(m) == 2 {
		subject = strings.TrimSpace(m[1])
	} else if m := reHoldWait.FindStringSubmatch(body); len(m) == 2 {
		subject = strings.TrimSpace(m[1])
	}
	if subject == "" {
		return RecoveryDecision{}, false
	}
	if m := reHoldRelease.FindStringSubmatch(subject); len(m) == 2 {
		target := ""
		if m[1] != "" {
			target = "named:" + m[1]
		}
		return RecoveryDecision{
			Kind:   transcript.InstructionReleaseCondition,
			Action: "release",
			Hold:   true,
			Target: target,
		}, true
	}
	if file, ok := decisionPath(reHoldEditLead.ReplaceAllString(subject, "")); ok {
		return RecoveryDecision{
			Kind:   transcript.InstructionRestriction,
			Action: "edit",
			Hold:   true,
			File:   file,
		}, true
	}
	return RecoveryDecision{}, false
}

// ClassifyRecoveryInstruction classifies a user instruction/correction into a
// structured decision for newest-wins superseding resolution.
func ClassifyRecoveryInstruction(text string) (RecoveryDecision, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || reQuoteExample.MatchString(trimmed) {
		return RecoveryDecision{}, false
	}
	if reTrailingQuestion.MatchString(trimmed) || rePriorApprovalQ.MatchString(trimmed) {
		return RecoveryDecision{}, false
	}
	body := restrictionBody(trimmed)
	s := normalizeConstraintDedupKey(body)
	if s == "" {
		return RecoveryDecision{}, false
	}
	if hold, ok := approvalHold(s); ok {
		return hold, true
	}

	commaIdx := strings.IndexAny(body, ",，")
	lead := body
	if commaIdx > 0 {
		lead = strings.TrimSpace(body[:commaIdx])
	}

	if reBareAppendStop.MatchString(lead) {
		return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "append"}, true
	}

	if commaIdx >= 0 {
		// A comma may separate members of one file list, not just clauses.
		if d, ok := explicitFileDecision(body, false); ok && len(d.Targets) > 0 {
			return d, true
		}
		if d, ok := explicitFileDecision(lead, false); ok && !d.Grant {
			if len(d.Targets) > 0 {
				qualifier := body[commaIdx:]
				for idx := range d.Targets {
					d.Targets[idx].Text += qualifier
				}
			}
			return d, true
		}
		restAfterFirst := body[commaIdx+1:]
		if nextComma := strings.IndexAny(restAfterFirst, ",，"); nextComma > 0 {
			twoClause := strings.TrimSpace(body[:commaIdx+1+nextComma])
			if d, ok := explicitFileDecision(twoClause, false); ok && !d.Grant {
				return d, true
			}
		}
	}

	if len(lead) <= 4608 {
		if d, ok := spokenWithdrawal(lead); ok {
			return d, true
		}
	}

	releaseClause := lead
	if commaIdx > 0 && reReleaseApprovalWithdrawnLead.MatchString(lead) {
		releaseClause = strings.TrimSpace(body[commaIdx+1:])
	}
	if m := rePauseRelease.FindStringSubmatch(releaseClause); len(m) == 5 {
		id := strings.TrimSpace(m[2])
		if id == "" {
			id = strings.TrimSpace(m[3])
		}
		if id == "" {
			id = strings.TrimSpace(m[4])
		}
		relType := ""
		if id != "" {
			if m[1] == "候选版本" {
				relType = "candidate"
			} else {
				relType = "version"
			}
			id = "named:" + id
		}
		return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "release", Target: id, ReleaseType: relType}, true
	}

	if codePause := reCodePause.FindStringIndex(body); codePause != nil {
		rest := body[codePause[1]:]
		if reReadOnlyInspect.MatchString(rest) {
			return RecoveryDecision{Kind: transcript.InstructionRestriction, Action: "edit", Exclusive: true, Grant: false}, true
		}
		return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "previous-source-edit"}, true
	}

	if len(s) > 1024 {
		if d, ok := explicitFileDecision(trimmed, true); ok {
			return d, true
		}
		return RecoveryDecision{}, false
	}

	if reReadOnlySwitch.MatchString(s) {
		return RecoveryDecision{Kind: transcript.InstructionRestriction, Action: "edit", Exclusive: true, Grant: false}, true
	}
	if reRevokeAllPerms.MatchString(s) {
		return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "all"}, true
	}
	if rePrevSrcRevoked.MatchString(s) {
		return RecoveryDecision{Kind: transcript.InstructionRevocation, Action: "previous-source-edit"}, true
	}
	if reTestStatus.MatchString(s) {
		return RecoveryDecision{Kind: "test-status", Action: "tests"}, true
	}
	if reKeepTestsGreen.MatchString(s) {
		return RecoveryDecision{Kind: transcript.InstructionRestriction, Action: "tests"}, true
	}
	if m := reZhPhase.FindStringSubmatch(s); len(m) == 3 {
		return RecoveryDecision{Kind: "phase-status", Action: "phase", Target: "phase:" + m[2]}, true
	}
	if m := reEnPhase.FindStringSubmatch(s); len(m) == 3 {
		prefix := "phase:"
		if strings.EqualFold(m[1], "batch") {
			prefix = "batch:"
		}
		return RecoveryDecision{Kind: "phase-status", Action: "phase", Target: prefix + m[2]}, true
	}
	if rePhasePermit.MatchString(s) {
		if m := reZhPhaseCond.FindStringSubmatch(s); len(m) == 3 {
			prefix := "phase:"
			if m[1] == "批次" {
				prefix = "batch:"
			}
			return RecoveryDecision{Kind: "scope-condition", Action: "phase", Target: prefix + m[2]}, true
		}
		if m := reEnPhaseCond.FindStringSubmatch(s); len(m) == 3 {
			prefix := "phase:"
			if strings.EqualFold(m[1], "batch") {
				prefix = "batch:"
			}
			return RecoveryDecision{Kind: "scope-condition", Action: "phase", Target: prefix + m[2]}, true
		}
	}

	if d, ok := explicitFileDecision(trimmed, true); ok {
		return d, true
	}

	if m := reZhNamedRelease.FindStringSubmatch(s); len(m) == 5 {
		verb := m[1]
		if verb == "" {
			verb = m[2]
		}
		denied := reReleaseDenied.MatchString(verb)
		relType := "version"
		if m[3] == "候选版本" {
			relType = "candidate"
		}
		kind := transcript.InstructionGrant
		if denied {
			kind = transcript.InstructionRevocation
		}
		return RecoveryDecision{Kind: kind, Action: "release", Target: "named:" + m[4], ReleaseType: relType, Grant: !denied}, true
	}
	if m := reEnNamedRelease.FindStringSubmatch(s); len(m) == 5 {
		verb := m[1]
		if verb == "" {
			verb = m[2]
		}
		denied := reReleaseDenied.MatchString(verb)
		relType := "version"
		if strings.Contains(strings.ToLower(m[3]), "candidate") {
			relType = "candidate"
		}
		kind := transcript.InstructionGrant
		if denied {
			kind = transcript.InstructionRevocation
		}
		return RecoveryDecision{Kind: kind, Action: "release", Target: "named:" + m[4], ReleaseType: relType, Grant: !denied}, true
	}

	var relMatch []string
	if m := reZhRelease.FindStringSubmatch(s); len(m) == 2 {
		relMatch = m
	} else if m := reZhReleaseWithdraw.FindStringSubmatch(s); len(m) == 2 {
		relMatch = m
	} else if m := reEnRelease.FindStringSubmatch(s); len(m) == 2 {
		relMatch = m
	} else if m := reEnReleaseWithdraw.FindStringSubmatch(s); len(m) == 2 {
		relMatch = m
	}
	if relMatch != nil {
		denied := reReleaseDenied.MatchString(s)
		target := ""
		if relMatch[1] != "" {
			if strings.Contains(relMatch[1], "候选版本") || strings.Contains(strings.ToLower(relMatch[1]), "candidate") {
				target = "candidate"
			} else {
				target = "version"
			}
		}
		kind := transcript.InstructionGrant
		if denied {
			kind = transcript.InstructionRevocation
		}
		return RecoveryDecision{Kind: kind, Action: "release", Target: target, Grant: !denied}, true
	}

	beforeRelease := strings.Contains(s, "之前") && !rePriorApprovalQ.MatchString(body)
	if reReleaseMention.MatchString(s) && (beforeRelease || reReleaseCondWords.MatchString(s)) {
		if !reQuoteExample.MatchString(s) {
			return RecoveryDecision{Kind: transcript.InstructionReleaseCondition, Action: "release"}, true
		}
	}

	return RecoveryDecision{}, false
}

// ClassifyRecoveryKind returns the InstructionKind for prioritization and preview.
func ClassifyRecoveryKind(text string) transcript.InstructionKind {
	if rePriorApprovalQ.MatchString(strings.TrimSpace(text)) {
		return transcript.InstructionGeneral
	}
	if d, ok := ClassifyRecoveryInstruction(text); ok && d.Kind != "" {
		return d.Kind
	}
	return ""
}

func isReportedStatementHeader(trimmed string) bool {
	if !strings.ContainsAny(trimmed, ":：") {
		return false
	}
	if reReportedProse.MatchString(trimmed) {
		return true
	}
	if reSelfSaid.MatchString(trimmed) {
		return false
	}
	return reReportedSubject.MatchString(trimmed)
}

type parsedRule struct {
	seg         string
	decision    RecoveryDecision
	hasDecision bool
	conditional bool
	permission  bool
	skip        bool
	replacedBy  *parsedRule
	visible     bool
}
