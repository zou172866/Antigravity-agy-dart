package security

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func IsSafeRegexWithFlags(pattern, flags string) (bool, string) {
	if pattern == "" || len(pattern) > MaxCustomRegexLength {
		return false, "Unsafe regex: empty or exceeds maximum length"
	}
	var flagSeen [128]bool
	for i := 0; i < len(flags); i++ {
		ch := flags[i]
		if ch >= 128 || !strings.ContainsRune("dgimsuvy", rune(ch)) || flagSeen[ch] {
			return false, "Unsafe regex: invalid or duplicate flags"
		}
		flagSeen[ch] = true
	}
	if flagSeen['u'] && flagSeen['v'] {
		return false, "Unsafe regex: conflicting u and v flags"
	}

	rootIgnoreCase := flagSeen['i']
	rootMultiline := flagSeen['m']
	rootDotAll := flagSeen['s']
	rootUnicode := flagSeen['u'] || flagSeen['v']
	inUnicodeSets := flagSeen['v']

	nonDetChoiceBits := 0
	unanchoredVarRepeatCharged := false
	anchoredOverlapPenaltyCharged := false
	barrierBypassCount := 0
	var preOptionalChoices []preOptEntry
	spaceWildcardUsed := false

	makeFrame := func(incomingPrev []prevEntry, isLook, inM, inS, inAnchor, inI, inU bool) *regexFrame {
		return &regexFrame{
			isLookaround:                  isLook,
			inMultiline:                   inM,
			inDotAll:                      inS,
			inIgnoreCase:                  inI,
			inUnicode:                     inU,
			incomingAnchoredStart:         inAnchor,
			curAnchoredStart:              inAnchor,
			allBranchesAnchored:           true,
			incomingPrev:                  clonePrevList(incomingPrev),
			curPrev:                       clonePrevList(incomingPrev),
			curEmpty:                      true,
			incomingNonDetBits:            nonDetChoiceBits,
			branchMaxNonDetBits:           nonDetChoiceBits,
			incomingUnanchoredCharged:     unanchoredVarRepeatCharged,
			branchAnyUnanchoredCharged:    unanchoredVarRepeatCharged,
			incomingAnchoredOverlap:       anchoredOverlapPenaltyCharged,
			branchAnyAnchoredOverlap:      anchoredOverlapPenaltyCharged,
			incomingBarrierBypass:         barrierBypassCount,
			branchMaxBarrierBypass:        barrierBypassCount,
			incomingSpaceWildcard:         spaceWildcardUsed,
			branchAnySpaceWildcard:        spaceWildcardUsed,
			incomingPreOptionalChoices:    clonePreOpt(preOptionalChoices),
			branchMergedPreOptionalChoice: clonePreOpt(preOptionalChoices),
		}
	}

	stack := []*regexFrame{makeFrame(nil, false, rootMultiline, rootDotAll, false, rootIgnoreCase, rootUnicode)}

	consumeNonDetBits := func(bits int) bool {
		nonDetChoiceBits += bits
		return nonDetChoiceBits <= maxNonDetChoiceBits
	}

	recordPreOptionalChoice := func(cs charSet, bits int, unanchored bool) {
		if cs.isEmpty() || bits <= 0 {
			return
		}
		if len(preOptionalChoices) >= 16 {
			last := &preOptionalChoices[len(preOptionalChoices)-1]
			last.cs.unionInto(cs)
			last.bits += bits
			if last.bits > maxNonDetChoiceBits {
				last.bits = maxNonDetChoiceBits
			}
			last.unanchored = last.unanchored || unanchored
			last.upgraded = false
			return
		}
		preOptionalChoices = append(preOptionalChoices, preOptEntry{cs: csClone(cs), bits: bits, unanchored: unanchored})
	}

	chargeVarRepeatInteraction := func(repeatCs charSet, isAnchored bool) bool {
		if !isAnchored {
			if !unanchoredVarRepeatCharged {
				unanchoredVarRepeatCharged = true
				if !consumeNonDetBits(8) {
					return false
				}
			}
			for idx := range preOptionalChoices {
				if !preOptionalChoices[idx].upgraded && csOverlaps(preOptionalChoices[idx].cs, repeatCs) {
					preOptionalChoices[idx].upgraded = true
					if !consumeNonDetBits(preOptionalChoices[idx].bits) {
						return false
					}
				}
			}
		} else if !spaceWildcardUsed && !anchoredOverlapPenaltyCharged {
			for _, e := range preOptionalChoices {
				if csOverlaps(e.cs, repeatCs) {
					anchoredOverlapPenaltyCharged = true
					if !consumeNonDetBits(4) {
						return false
					}
					break
				}
			}
		}
		return true
	}

	chargeBarrierBypass := func(activePrev []prevEntry, repeatCs charSet, isAnchored bool) bool {
		if !isAnchored && repeatCs.nonASCIIWild && len(activePrev) > 0 {
			broad := 0
			for _, p := range activePrev {
				if p.cs.nonASCIIWild && csOverlaps(p.cs, repeatCs) {
					broad++
				}
			}
			if broad >= 2 {
				return false
			}
		}
		barrierBypassCount++
		return barrierBypassCount <= 3
	}

	chargeOptionalChoice := func(choiceCs charSet, baseBits int, activePrev []prevEntry, isAnchored bool) bool {
		overlapsPrev := rawPrevOverlapsCs(activePrev, choiceCs)
		if !isAnchored {
			if overlapsPrev {
				mult := 2
				if barrierBypassCount >= 3 && prevOverlapsCs(activePrev, choiceCs) {
					mult = 3
				}
				return consumeNonDetBits(baseBits * mult)
			}
			recordPreOptionalChoice(choiceCs, baseBits, true)
			return consumeNonDetBits(baseBits)
		}
		if spaceWildcardUsed && prevOverlapsCs(activePrev, choiceCs) {
			return consumeNonDetBits(baseBits * 2)
		}
		if overlapsPrev && !spaceWildcardUsed && !anchoredOverlapPenaltyCharged {
			anchoredOverlapPenaltyCharged = true
			if !consumeNonDetBits(4) {
				return false
			}
		} else if !overlapsPrev {
			recordPreOptionalChoice(choiceCs, baseBits, false)
		}
		return consumeNonDetBits(baseBits)
	}

	recordLookaroundVarRepeat := func(nextList []prevEntry) {
		if len(nextList) == 0 {
			return
		}
		for k := len(stack) - 1; k >= 1; k-- {
			if stack[k].isLookaround {
				stack[k].lookaroundVarPrevs = unionPrevLists(stack[k].lookaroundVarPrevs, nextList)
				break
			}
		}
	}

	anyLookaround := func() bool {
		for _, f := range stack {
			if f.isLookaround {
				return true
			}
		}
		return false
	}

	consumeAtom := func(atomCs charSet, q *regexQuantifier, isZeroWidth bool) bool {
		top := stack[len(stack)-1]
		if isZeroWidth {
			return !(q != nil && q.isRepeating)
		}
		if top.curEmpty {
			top.startCs.unionInto(atomCs)
		}
		top.hasAtoms = true
		top.allChars.unionInto(atomCs)
		if q != nil {
			if readQuantifier(pattern, q.end) != nil {
				return false
			}
			top.hasQuantifier = true
			if q.minZero {
				top.hasOptionalQuantifier = true
			}
			if q.isVariableRepeat {
				if !chargeVarRepeatInteraction(atomCs, top.curAnchoredStart) {
					return false
				}
				if prevOverlapsCs(top.curPrev, atomCs) {
					allSpace := len(top.curPrev) > 0
					for _, p := range top.curPrev {
						if !csEquals(p.cs, csSpace) {
							allSpace = false
							break
						}
					}
					isSingleSpaceWildcard := !spaceWildcardUsed &&
						top.curAnchoredStart && !top.inMultiline && !top.inDotAll &&
						csEquals(atomCs, csDot) && !anyLookaround() && allSpace
					if !isSingleSpaceWildcard {
						return false
					}
					spaceCost := 9
					if anchoredOverlapPenaltyCharged {
						spaceCost = 5
					}
					if !consumeNonDetBits(spaceCost) {
						return false
					}
					for idx := range preOptionalChoices {
						if !preOptionalChoices[idx].upgraded && (csOverlaps(preOptionalChoices[idx].cs, atomCs) || csOverlaps(preOptionalChoices[idx].cs, csSpace)) {
							preOptionalChoices[idx].upgraded = true
							if !consumeNonDetBits(preOptionalChoices[idx].bits) {
								return false
							}
						}
					}
					spaceWildcardUsed = true
					top.usedSpaceWildcard = true
				} else if rawPrevOverlapsCs(top.curPrev, atomCs) {
					if !chargeBarrierBypass(top.curPrev, atomCs, top.curAnchoredStart) {
						return false
					}
				}
				var nextList []prevEntry
				if !atomCs.isEmpty() {
					nextList = []prevEntry{{cs: atomCs}}
				}
				recordLookaroundVarRepeat(nextList)
				retained := retainOverlappingPrev(top.curPrev, atomCs)
				if q.minZero {
					top.curPrev = unionPrevLists(top.curPrev, nextList)
				} else {
					top.curPrev = unionPrevLists(retained, nextList)
					top.curEmpty = false
				}
			} else if !q.minZero {
				top.curPrev = filterOverlappingPrev(top.curPrev, atomCs)
				top.curEmpty = false
			} else if !chargeOptionalChoice(atomCs, 1, top.curPrev, top.curAnchoredStart) {
				return false
			}
		} else {
			top.curPrev = filterOverlappingPrev(top.curPrev, atomCs)
			top.curEmpty = false
		}
		return true
	}

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		top := stack[len(stack)-1]

		if ch == '\\' {
			esc, ok := parseEscape(pattern, i, false, top.inIgnoreCase, top.inUnicode, inUnicodeSets)
			if !ok {
				return false, "Unsafe regex: unsupported escape or backreference"
			}
			q := readQuantifier(pattern, esc.end)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			endPos := esc.end
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += pattern[i:endPos]
			}
			if !consumeAtom(esc.cs, q, esc.isZeroWidth) {
				return false, "Unsafe regex: overlapping or nested quantifier"
			}
			i = endPos - 1
			continue
		}

		if ch == '[' {
			ccEnd, ccCs, ok := parseCharClass(pattern, i, top.inIgnoreCase, top.inUnicode, inUnicodeSets)
			if !ok {
				return false, "Unsafe regex: invalid character class"
			}
			q := readQuantifier(pattern, ccEnd)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			endPos := ccEnd
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += "["
				if q != nil {
					top.curBranch += pattern[ccEnd:q.end]
				}
			}
			if !consumeAtom(ccCs, q, false) {
				return false, "Unsafe regex: overlapping or nested quantifier"
			}
			i = endPos - 1
			continue
		}

		if ch == '(' {
			if len(stack) >= 7 {
				return false, "Unsafe regex: group nesting exceeds maximum depth"
			}
			isLook := false
			childM := top.inMultiline
			childS := top.inDotAll
			childI := top.inIgnoreCase
			if i+1 < len(pattern) && pattern[i+1] == '?' {
				if i+2 < len(pattern) && pattern[i+2] == ':' {
					i += 2
				} else if i+2 < len(pattern) && (pattern[i+2] == '=' || pattern[i+2] == '!') {
					isLook = true
					i += 2
				} else if i+3 < len(pattern) && pattern[i+2] == '<' && (pattern[i+3] == '=' || pattern[i+3] == '!') {
					isLook = true
					i += 3
				} else if i+2 < len(pattern) && pattern[i+2] == '<' {
					closeAngle := strings.IndexByte(pattern[i+3:], '>')
					if closeAngle == -1 {
						return false, "Unsafe regex: unterminated group name"
					}
					i = i + 3 + closeAngle
				} else {
					if m := modGroupRE.FindStringSubmatch(pattern[i+2:]); m != nil {
						if strings.ContainsRune(m[1], 'i') {
							childI = true
						}
						if strings.ContainsRune(m[2], 'i') {
							childI = false
						}
						if strings.ContainsRune(m[1], 'm') {
							childM = true
						}
						if strings.ContainsRune(m[2], 'm') {
							childM = false
						}
						if strings.ContainsRune(m[1], 's') {
							childS = true
						}
						if strings.ContainsRune(m[2], 's') {
							childS = false
						}
						i += 1 + len(m[0])
					} else if dm := modDirectiveRE.FindStringSubmatch(pattern[i+2:]); dm != nil && (dm[1] != "" || dm[2] != "") {
						if strings.ContainsRune(dm[1], 'i') {
							top.inIgnoreCase = true
						}
						if strings.ContainsRune(dm[2], 'i') {
							top.inIgnoreCase = false
						}
						if strings.ContainsRune(dm[1], 'm') {
							top.inMultiline = true
						}
						if strings.ContainsRune(dm[2], 'm') {
							top.inMultiline = false
						}
						if strings.ContainsRune(dm[1], 's') {
							top.inDotAll = true
						}
						if strings.ContainsRune(dm[2], 's') {
							top.inDotAll = false
						}
						i += 1 + len(dm[0])
						continue
					} else {
						return false, "Unsafe regex: unsupported group syntax"
					}
				}
			}
			if isLook && anyLookaround() {
				return false, "Unsafe regex: nested lookaround"
			}
			stack = append(stack, makeFrame(top.curPrev, isLook, childM, childS, top.curAnchoredStart, childI, top.inUnicode))
			continue
		}

		if ch == '|' {
			top.hasAlternation = true
			top.branches = append(top.branches, top.curBranch)
			top.curBranch = ""
			top.branchEndPrevs = append(top.branchEndPrevs, top.curPrev)
			if top.curEmpty {
				top.canMatchEmpty = true
			}
			top.allBranchesAnchored = top.allBranchesAnchored && top.curAnchoredStart
			top.curAnchoredStart = top.incomingAnchoredStart
			top.curPrev = clonePrevList(top.incomingPrev)
			top.curEmpty = true
			if nonDetChoiceBits > top.branchMaxNonDetBits {
				top.branchMaxNonDetBits = nonDetChoiceBits
			}
			top.branchAnyUnanchoredCharged = top.branchAnyUnanchoredCharged || unanchoredVarRepeatCharged
			top.branchAnyAnchoredOverlap = top.branchAnyAnchoredOverlap || anchoredOverlapPenaltyCharged
			if barrierBypassCount > top.branchMaxBarrierBypass {
				top.branchMaxBarrierBypass = barrierBypassCount
			}
			top.branchAnySpaceWildcard = top.branchAnySpaceWildcard || spaceWildcardUsed
			mergePreOptionalInto(&top.branchMergedPreOptionalChoice, preOptionalChoices)
			nonDetChoiceBits = top.incomingNonDetBits
			unanchoredVarRepeatCharged = top.incomingUnanchoredCharged
			anchoredOverlapPenaltyCharged = top.incomingAnchoredOverlap
			barrierBypassCount = top.incomingBarrierBypass
			spaceWildcardUsed = top.incomingSpaceWildcard
			preOptionalChoices = clonePreOpt(top.incomingPreOptionalChoices)
			continue
		}

		if ch == ')' {
			if len(stack) <= 1 {
				return false, "Unsafe regex: unmatched closing parenthesis"
			}
			frame := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			parent := stack[len(stack)-1]
			frame.branches = append(frame.branches, frame.curBranch)
			frame.branchEndPrevs = append(frame.branchEndPrevs, frame.curPrev)
			if frame.curEmpty {
				frame.canMatchEmpty = true
			}
			frame.allBranchesAnchored = frame.allBranchesAnchored && frame.curAnchoredStart

			if frame.hasAlternation {
				if frame.branchMaxNonDetBits > nonDetChoiceBits {
					nonDetChoiceBits = frame.branchMaxNonDetBits
				}
				unanchoredVarRepeatCharged = frame.branchAnyUnanchoredCharged || unanchoredVarRepeatCharged
				anchoredOverlapPenaltyCharged = frame.branchAnyAnchoredOverlap || anchoredOverlapPenaltyCharged
				if frame.branchMaxBarrierBypass > barrierBypassCount {
					barrierBypassCount = frame.branchMaxBarrierBypass
				}
				spaceWildcardUsed = frame.branchAnySpaceWildcard || spaceWildcardUsed
				mergePreOptionalInto(&frame.branchMergedPreOptionalChoice, preOptionalChoices)
				preOptionalChoices = frame.branchMergedPreOptionalChoice
			}

			selfAmbiguous := frame.hasAlternation && hasAmbiguousAlternation(frame.branches, frame.inIgnoreCase, frame.inUnicode)
			groupHasAmbiguousAlt := frame.hasAmbiguousAlt || selfAmbiguous

			var outgoingPrev []prevEntry
			for _, bp := range frame.branchEndPrevs {
				outgoingPrev = unionPrevLists(outgoingPrev, bp)
			}

			q := readQuantifier(pattern, i+1)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			if q != nil && readQuantifier(pattern, q.end) != nil {
				return false, "Unsafe regex: chained quantifiers"
			}

			safeBoundedGroup := false
			if q != nil && q.isRepeating {
				if frame.isLookaround {
					return false, "Unsafe regex: quantified lookaround"
				}
				if groupHasAmbiguousAlt {
					return false, "Unsafe regex: quantified ambiguous alternation"
				}
				if frame.hasAlternation {
					hasNonASCIIBranch := frame.allChars.hasNonASCII()
					for _, br := range frame.branches {
						for j := 0; j < len(br); j++ {
							if br[j] >= 0x80 {
								hasNonASCIIBranch = true
								break
							}
						}
					}
					if hasNonASCIIBranch {
						return false, "Unsafe regex: quantified non-ASCII alternation"
					}
				}
				if frame.canMatchEmpty {
					return false, "Unsafe regex: quantified nullable group"
				}
				if frame.hasQuantifier {
					safeBoundedGroup = !q.isUnbounded &&
						q.max <= 8 &&
						!frame.hasAlternation &&
						!frame.hasNestedGroup &&
						!frame.hasOptionalQuantifier &&
						!frame.usedSpaceWildcard &&
						!frame.startCs.isEmpty() &&
						!rawPrevOverlapsCs(outgoingPrev, frame.startCs)
					if !safeBoundedGroup {
						return false, "Unsafe regex: nested quantifier in group"
					}
				}
			}

			parent.hasNestedGroup = true
			if frame.hasQuantifier || q != nil {
				parent.hasQuantifier = true
			}
			if frame.hasOptionalQuantifier || (q != nil && q.minZero) {
				parent.hasOptionalQuantifier = true
			}
			if frame.usedSpaceWildcard {
				parent.usedSpaceWildcard = true
			}
			if groupHasAmbiguousAlt {
				parent.hasAmbiguousAlt = true
			}
			if len(stack) > 1 {
				parent.curBranch += "(" + strings.Join(frame.branches, "|") + ")"
				if q != nil {
					parent.curBranch += pattern[i+1 : q.end]
				}
			}

			if frame.isLookaround {
				if q != nil && q.minZero {
					return false, "Unsafe regex: optional lookaround"
				}
				if frame.hasAlternation && (selfAmbiguous || frame.canMatchEmpty) {
					altBits := ceilLog2(len(frame.branches))
					if !chargeOptionalChoice(frame.allChars, altBits, frame.incomingPrev, parent.curAnchoredStart) {
						return false, "Unsafe regex: nondeterministic branching budget exceeded"
					}
				}
				if len(frame.lookaroundVarPrevs) > 0 {
					parent.curPrev = unionPrevLists(parent.curPrev, frame.lookaroundVarPrevs)
				}
			} else {
				if frame.hasAtoms {
					if parent.curEmpty {
						parent.startCs.unionInto(frame.startCs)
					}
					parent.hasAtoms = true
					parent.allChars.unionInto(frame.allChars)
				}
				if q != nil && q.isVariableRepeat {
					groupCs := csAll
					if frame.hasAtoms {
						groupCs = csClone(frame.allChars)
					}
					canUseStart := frame.hasAtoms &&
						!frame.canMatchEmpty &&
						!frame.hasAlternation &&
						!frame.hasNestedGroup &&
						!frame.hasOptionalQuantifier &&
						!frame.usedSpaceWildcard &&
						!frame.startCs.isEmpty() &&
						(!frame.hasQuantifier || safeBoundedGroup) &&
						!rawPrevOverlapsCs(frame.incomingPrev, frame.startCs)
					entryCs := groupCs
					if canUseStart {
						entryCs = frame.startCs
					}
					if !chargeVarRepeatInteraction(groupCs, parent.curAnchoredStart) {
						return false, "Unsafe regex: nondeterministic branching budget exceeded"
					}
					if prevOverlapsCs(frame.incomingPrev, entryCs) {
						return false, "Unsafe regex: overlapping repeated group"
					}
					if rawPrevOverlapsCs(frame.incomingPrev, entryCs) {
						if !chargeBarrierBypass(frame.incomingPrev, entryCs, parent.curAnchoredStart) {
							return false, "Unsafe regex: barrier bypass limit exceeded"
						}
					}
					var nextList []prevEntry
					if !groupCs.isEmpty() {
						nextList = []prevEntry{{cs: groupCs}}
					}
					recordLookaroundVarRepeat(nextList)
					retained := retainOverlappingPrev(frame.incomingPrev, groupCs)
					if q.minZero {
						parent.curPrev = unionPrevLists(frame.incomingPrev, nextList)
					} else {
						parent.curPrev = unionPrevLists(retained, nextList)
						if !frame.canMatchEmpty {
							parent.curEmpty = false
						}
					}
				} else {
					if frame.hasAlternation && (selfAmbiguous || frame.canMatchEmpty) {
						altBits := ceilLog2(len(frame.branches))
						if !chargeOptionalChoice(frame.allChars, altBits, frame.incomingPrev, parent.curAnchoredStart) {
							return false, "Unsafe regex: nondeterministic branching budget exceeded"
						}
					}
					mergedPrev := outgoingPrev
					if q != nil && q.minZero {
						var optCs charSet
						if frame.hasAtoms {
							optCs = frame.allChars
						}
						if !chargeOptionalChoice(optCs, 1, frame.incomingPrev, parent.curAnchoredStart) {
							return false, "Unsafe regex: nondeterministic branching budget exceeded"
						}
						mergedPrev = unionPrevLists(mergedPrev, frame.incomingPrev)
					} else {
						if frame.allBranchesAnchored {
							parent.curAnchoredStart = true
						}
						if !frame.canMatchEmpty {
							parent.curEmpty = false
						}
					}
					parent.curPrev = mergedPrev
				}
			}

			if q != nil {
				i = q.end - 1
			}
			continue
		}

		if ch == '.' {
			q := readQuantifier(pattern, i+1)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			dotCs := csDot
			if top.inDotAll {
				dotCs = csAll
			}
			if !consumeAtom(dotCs, q, false) {
				return false, "Unsafe regex: overlapping or nested wildcard quantifier"
			}
			endPos := i + 1
			if q != nil {
				endPos = q.end
			}
			if len(stack) > 1 {
				top.curBranch += "."
				if q != nil {
					top.curBranch += pattern[i+1 : q.end]
				}
			}
			if q != nil {
				i = q.end - 1
			}
			_ = endPos
			continue
		}

		if ch == '+' || ch == '*' || ch == '?' || ch == '{' {
			q := readQuantifier(pattern, i)
			if q != nil && q.invalid {
				return false, "Unsafe regex: invalid or excessive quantifier bounds"
			}
			if q != nil {
				top.hasQuantifier = true
				if readQuantifier(pattern, q.end) != nil {
					return false, "Unsafe regex: chained quantifiers"
				}
				if len(stack) > 1 {
					top.curBranch += pattern[i:q.end]
				}
				i = q.end - 1
				continue
			}
		}

		if ch == '^' || ch == '$' {
			aq := readQuantifier(pattern, i+1)
			if aq != nil && (aq.invalid || aq.isRepeating) {
				return false, "Unsafe regex: quantified anchor"
			}
			if len(stack) > 1 {
				top.curBranch += string(ch)
			}
			insideLook := top.isLookaround || anyLookaround()
			if !top.inMultiline && !insideLook {
				top.curPrev = nil
				if ch == '^' && top.curEmpty {
					top.curAnchoredStart = true
				}
			}
			if aq != nil {
				i = aq.end - 1
			}
			continue
		}

		litRune, litLen := utf8.DecodeRuneInString(pattern[i:])
		if len(stack) > 1 {
			top.curBranch += pattern[i : i+litLen]
		}
		litQ := readQuantifier(pattern, i+litLen)
		if litQ != nil && litQ.invalid {
			return false, "Unsafe regex: invalid or excessive quantifier bounds"
		}
		if !consumeAtom(csFromCode(litRune, top.inIgnoreCase, top.inUnicode), litQ, false) {
			return false, "Unsafe regex: overlapping literal quantifier"
		}
		if litQ != nil {
			if len(stack) > 1 {
				top.curBranch += pattern[i+litLen : litQ.end]
			}
			i = litQ.end - 1
		} else if litLen > 1 {
			i += litLen - 1
		}
	}

	if len(stack) != 1 {
		return false, "Unsafe regex: unclosed group"
	}
	return true, ""
}

func ceilLog2(n int) int {
	if n <= 2 {
		return 1
	}
	bits := 0
	v := n - 1
	for v > 0 {
		bits++
		v >>= 1
	}
	return bits
}

func isRE2EscapeLetter(c byte) bool {
	switch c {
	case 'a', 'b', 'B', 'd', 'D', 'f', 'n', 'r', 's', 'S', 't', 'v', 'w', 'W', 'x', 'p', 'P', 'A', 'z', 'Q', 'E', 'C':
		return true
	}
	return false
}

func isRegexMetaChar(c byte) bool {
	switch c {
	case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
		return true
	}
	return false
}

func translateJSToRE2(pattern string) (string, error) {
	var b strings.Builder
	b.Grow(len(pattern))
	inClass := false

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if ch == '\\' {
			if i+1 >= len(pattern) {
				b.WriteByte(ch)
				continue
			}
			nx := pattern[i+1]
			if nx == 'u' {
				if i+2 < len(pattern) && pattern[i+2] == '{' {
					if m := uBraceRE.FindStringSubmatch(pattern[i+2:]); m != nil {
						b.WriteString(`\x{`)
						b.WriteString(m[1])
						b.WriteByte('}')
						i += 1 + len(m[0])
						continue
					}
				}
				if i+5 < len(pattern) && isHexDigit(pattern[i+2]) && isHexDigit(pattern[i+3]) && isHexDigit(pattern[i+4]) && isHexDigit(pattern[i+5]) {
					hi, _ := strconv.ParseInt(pattern[i+2:i+6], 16, 32)
					if hi >= 0xd800 && hi <= 0xdbff && i+11 < len(pattern) && pattern[i+6] == '\\' && pattern[i+7] == 'u' &&
						isHexDigit(pattern[i+8]) && isHexDigit(pattern[i+9]) && isHexDigit(pattern[i+10]) && isHexDigit(pattern[i+11]) {
						lo, _ := strconv.ParseInt(pattern[i+8:i+12], 16, 32)
						if lo >= 0xdc00 && lo <= 0xdfff {
							cp := utf16.DecodeRune(rune(hi), rune(lo))
							fmt.Fprintf(&b, `\x{%x}`, cp)
							i += 11
							continue
						}
					}
					fmt.Fprintf(&b, `\x{%s}`, pattern[i+2:i+6])
					i += 5
					continue
				}
			}
			if inClass {
				if nx == '/' || (!isRE2EscapeLetter(nx) && nx != '\\' && nx != ']' && nx != '^' && nx != '-') {
					b.WriteByte(nx)
					i++
					continue
				}
				b.WriteByte('\\')
				b.WriteByte(nx)
				i++
				continue
			}
			if !isRE2EscapeLetter(nx) && !isRegexMetaChar(nx) {
				b.WriteByte(nx)
				i++
				continue
			}
			b.WriteByte('\\')
			b.WriteByte(nx)
			i++
			continue
		}

		if ch == '[' && !inClass {
			inClass = true
			b.WriteByte(ch)
			if i+1 < len(pattern) && pattern[i+1] == '^' {
				b.WriteByte('^')
				i++
			}
			if i+1 < len(pattern) && pattern[i+1] == ']' {
				b.WriteByte(']')
				i++
			}
			continue
		}
		if ch == ']' && inClass {
			inClass = false
			b.WriteByte(ch)
			continue
		}
		if !inClass && ch == '(' && i+1 < len(pattern) && pattern[i+1] == '?' {
			if i+2 < len(pattern) && (pattern[i+2] == '=' || pattern[i+2] == '!') {
				return "", fmt.Errorf("unsupported syntax (lookaround) in RE2: %q", pattern)
			}
			if i+3 < len(pattern) && pattern[i+2] == '<' && (pattern[i+3] == '=' || pattern[i+3] == '!') {
				return "", fmt.Errorf("unsupported syntax (lookaround) in RE2: %q", pattern)
			}
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}

func CompileUserRegex(pattern string, caseSensitive, multiline bool) (*regexp.Regexp, error) {
	flags := "u"
	if !caseSensitive {
		flags += "i"
	}
	if multiline {
		flags += "ms"
	}
	if safe, reason := IsSafeRegexWithFlags(pattern, flags); !safe {
		return nil, fmt.Errorf("%s", reason)
	}
	translated, err := translateJSToRE2(pattern)
	if err != nil {
		return nil, err
	}
	var prefix strings.Builder
	if !caseSensitive || multiline {
		prefix.WriteString("(?")
		if !caseSensitive {
			prefix.WriteByte('i')
		}
		if multiline {
			prefix.WriteString("ms")
		}
		prefix.WriteByte(')')
	}
	re, err := regexp.Compile(prefix.String() + translated)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	return re, nil
}
