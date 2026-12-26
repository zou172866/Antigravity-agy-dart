//go:build windows && (amd64 || arm64)

package islandwin

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"strconv"
)

// ComputeLayoutMetrics sizes the expanded card for the current state.
func (r *IslandRenderer) ComputeLayoutMetrics(state *IslandState) LayoutMetrics {
	m := defaultLayoutMetrics()
	t := state.CurrentTheme()
	lay := r.buildExpandedLayout(state, &t)
	bt := t.BorderThick * 2.0
	topPad := float64(lay.expTop - 12.0)
	needed := math.Ceil(float64(lay.totalH) + topPad + 12.0 + bt + 2.0)
	m.CardH = math.Max(160.0, needed)
	m.MinWinH = math.Max(256.0, math.Ceil(m.CardH+44.0))
	m.PillTubeInnerW = float64(r.lastPillTubeInnerW)
	m.HeroTubeInnerW = float64(lay.heroTubeInnerW)
	m.TTLTrackInnerW = float64(lay.ttlTrackInnerW)
	return m
}

func ttlColorFor(t *ThemeDef, liveTTL int) uint32 {
	switch {
	case liveTTL < 0:
		return t.TextMuted
	case liveTTL <= 45:
		return t.TTLCrit
	case liveTTL <= 90:
		return t.TTLWarn
	}
	return t.TTLOk
}

func (r *IslandRenderer) drawPillView(state *IslandState, t *ThemeDef, morph *MorphFrame, nowMs int64) {
	if morph.PillOpacity <= 0.005 || r.rt == 0 {
		return
	}
	isComic := t.IsComic

	const x0 = float32(81.0)
	const y0 = float32(12.0)
	const w = float32(248.0)
	const h = float32(36.0)
	const cy = y0 + h*0.5

	savedTx := r.curTx
	ps := float32(morph.PillScale)
	r.setTransform(scaleMatrix(ps, ps, pt(x0+w*0.5, cy)).Mul(savedTx))

	dotColor := watermarkPick(state.Watermark, t.CritColor, t.WarnColor, t.OkColor)
	fill1 := watermarkPick(state.Watermark, t.FillCrit1, t.FillWarn1, t.FillOk1)
	fill2 := watermarkPick(state.Watermark, t.FillCrit2, t.FillWarn2, t.FillOk2)

	// Col 0: status dot / 45deg diamond beacon + busy halo (13x13, Margin -2,0,4,0).
	dotCx := x0 - 2.0 + 6.5
	if isComic {
		if morph.HaloOpacity > 0.005 {
			haloR := 6.2 * float32(morph.HaloScale)
			r.drawDiamond(pt(dotCx, cy), haloR, dotColor, float32(morph.HaloOpacity), 0, 0.0)
		}
		r.drawDiamond(pt(dotCx, cy), 4.5, dotColor, 1.0, t.ComicInkColor(), 1.5)
	} else {
		if morph.HaloOpacity > 0.005 {
			haloR := 5.5 * float32(morph.HaloScale)
			r.fillEllipse(pt(dotCx, cy), haloR, haloR, r.brush(dotColor, float32(morph.HaloOpacity)))
		}
		r.fillEllipse(pt(dotCx, cy), 3.75, 3.75, r.brush(dotColor, 1))
	}

	// Col 1: tokens + pct.
	curX := x0 + 15.0
	tokStr := "--"
	pctStr := ""
	if state.HasUsage {
		tokStr = FormatCompactTokens(state.ContextTokens)
		pctStr = strconv.Itoa(clampi(state.ContextPct, 0, 100)) + "%"
	}

	if isComic {
		tokSz := r.measureComicText(tokStr, 12.5, true, 2.2, 1.0, t.HasComicSecondaryShadow())
		r.drawComicText(curX, cy-tokSz.Height*0.5, tokStr, 12.5, true,
			t.ComicHeroFillColor(), t.ComicInkColor(), 2.2, 1.0,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), 0.0)
		curX += tokSz.Width
	} else {
		tokSz := r.measureText(tokStr, 12.5, dwriteFontWeightBold, true)
		r.drawPlainText(rectF(curX, y0, curX+ceilf(tokSz.Width)+2.0, y0+h),
			tokStr, 12.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
		curX += ceilf(tokSz.Width)
	}

	if pctStr != "" {
		curX += 4.0
		pctWeight := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightMedium)
		pctSz := r.measureText(pctStr, 10.5, pctWeight, true)
		r.drawPlainText(rectF(curX, y0, curX+ceilf(pctSz.Width)+2.0, y0+h),
			pctStr, 10.5, pctWeight, t.TextMuted,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
		curX += ceilf(pctSz.Width)
	}

	// Right-side columns measured right-to-left: bolt, TTL, divider.
	rightX := x0 + w

	boltColor := t.TextMuted
	if state.KeepaliveOn {
		boltColor = t.KeepOnFg
	}
	r.drawIconBolt(rectF(rightX-11.0, cy-5.5, rightX, cy+5.5), boltColor)
	rightX -= 11.0 + 6.0

	liveTTL := state.ComputeLiveTTL(nowMs)
	var ttlStr string
	switch {
	case liveTTL < 0:
		ttlStr = "--:--"
	case liveTTL == 0:
		ttlStr = "00:00"
	default:
		ttlStr = FormatTTL(liveTTL)
	}
	ttlColor := ttlColorFor(t, liveTTL)
	ttlWeight := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold)
	ttlTextSz := r.measureText(ttlStr, 11.5, ttlWeight, true)
	ttlTextW := ceilf(ttlTextSz.Width)
	r.drawPlainText(rectF(rightX-ttlTextW-1.0, y0, rightX+1.0, y0+h),
		ttlStr, 11.5, ttlWeight, ttlColor,
		dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)
	rightX -= ttlTextW

	ttlPfxSz := r.measureText("TTL", 9.5, dwriteFontWeightMedium, false)
	ttlPfxW := ceilf(ttlPfxSz.Width)
	rightX -= 4.0
	r.drawPlainText(rectF(rightX-ttlPfxW-1.0, y0, rightX+1.0, y0+h),
		"TTL", 9.5, dwriteFontWeightMedium, t.TextMuted,
		dwriteTextAlignTrailing, dwriteParaAlignCenter, false, false)
	rightX -= ttlPfxW

	// Col 3: divider 1x11, Margin(0,0,8,0).
	rightX -= 8.0
	r.fillRect(rectF(rightX-1.0, cy-5.5, rightX, cy+5.5), r.brush(t.Divider, 1))
	rightX -= 1.0

	// Col 2: mini gauge (segmented battle HUD bar for comic, thermometer otherwise).
	thermL := curX + 8.0
	thermR := rightX - 8.0
	thermW := thermR - thermL
	if thermW > 18.0 {
		if isComic {
			inkCol := t.ComicInkColor()
			r.fillRR(rectF(thermL, cy-4.5, thermR, cy+4.5), 2.0, 2.0, r.brush(inkCol, 1))
			slot := rectF(thermL+2.0, cy-2.5, thermR-2.0, cy+2.5)
			r.fillRect(slot, r.brush(t.TrackBg, 1))

			innerW := maxf32(4.0, slot.Right-slot.Left)
			r.lastPillTubeInnerW = innerW
			fillW := clampf(float32(morph.PillFillW), 0.0, innerW)
			if fillW > 0.3 {
				fr := rectF(slot.Left, slot.Top, slot.Left+fillW, slot.Bottom)
				if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
					r.fillRect(fr, uintptr(grad))
					grad.Release()
				}
				r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.3), r.brush(0x58FFFFFF, 1))
				r.fillRect(rectF(fr.Left, fr.Bottom-1.3, fr.Right, fr.Bottom), r.brush(0x48000000, 1))
				if fillW < innerW-1.0 {
					r.fillRect(rectF(fr.Right, slot.Top, minf32(slot.Right, fr.Right+1.6), slot.Bottom), r.brush(inkCol, 1))
				}
			}
			for sxDiv := slot.Left + 10.0; sxDiv < slot.Right-2.5; sxDiv += 10.0 {
				r.fillRect(rectF(sxDiv, slot.Top, sxDiv+1.3, slot.Bottom), r.brush(0x70000000, 1))
			}
		} else {
			thermTop := cy - 5.5
			// PillTrack: Margin(7,0,0,0), Height=6, right radius 3, Border 0,1,1,1.
			trackRect := rectF(thermL+7.0, thermTop+2.5, thermR, thermTop+8.5)
			r.drawRightRoundedRect(trackRect, 3.0, r.brush(t.TrackBg, 1), r.strokeBrushOf(t.TrackBorder, 1), 1.0, false)

			// PillThermBulbOuter: diameter 10.5, stroke 1.0.
			bulbC := pt(thermL+5.25, cy)
			r.fillEllipse(bulbC, 4.75, 4.75, r.brush(t.TrackBg, 1))
			r.drawEllipse(bulbC, 4.75, 4.75, r.brush(t.TrackBorder, 1), 1.0)

			// PillTrackInner: Margin(8,0,1,0), Height=4.
			innerL := thermL + 8.0
			innerR := thermR - 1.0
			innerW := maxf32(4.0, innerR-innerL)
			r.lastPillTubeInnerW = innerW
			innerTop := thermTop + 3.5
			innerBot := thermTop + 7.5

			fillW := clampf(float32(morph.PillFillW), 0.0, innerW)
			if fillW > 0.2 {
				fr := rectF(innerL, innerTop, innerL+fillW, innerBot)
				if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
					r.drawRightRoundedRect(fr, 2.0, uintptr(grad), 0, 0.0, true)
					grad.Release()
				}
			}

			// PillThermNeck 5x4 at x+6, bulb fill 8.5, specular dot 2.5.
			r.fillRect(rectF(thermL+6.0, thermTop+3.5, thermL+11.0, thermTop+7.5), r.brush(fill1, 1))
			r.fillEllipse(bulbC, 4.25, 4.25, r.brush(fill1, 1))
			r.fillEllipse(pt(thermL+3.75, thermTop+3.45), 1.25, 1.25, r.brush(0xAAFFFFFF, 1))

			// 3 ticks at 1/4, 2/4, 3/4.
			tickY := thermTop + 2.5
			qW := innerW * 0.25
			r.fillRect(rectF(innerL+qW-1.0, tickY, innerL+qW, tickY+2.5), r.brush(t.TickNormal, 1))
			r.fillRect(rectF(innerL+qW*2.0-1.0, tickY, innerL+qW*2.0, tickY+3.5), r.brush(t.TickNormal, 1))
			r.fillRect(rectF(innerL+qW*3.0-1.0, tickY, innerL+qW*3.0, tickY+3.5), r.brush(t.TickWarn, 1))
		}
	}

	r.setTransform(savedTx)
}

func (r *IslandRenderer) drawRoundedBox(rc D2D1RectF, radius float32, bg, border uint32, bw, opMul float32) {
	half := bw * 0.5
	inset := rectF(rc.Left+half, rc.Top+half, rc.Right-half, rc.Bottom-half)
	rr := maxf32(0.0, radius-half)
	if bg>>24 != 0 {
		r.fillRR(inset, rr, rr, r.brush(bg, opMul))
	}
	if bw > 0.05 && border>>24 != 0 {
		r.drawRR(inset, rr, rr, r.brush(border, opMul), bw, 0)
	}
}

func (r *IslandRenderer) drawComicControlBox(t *ThemeDef, rc D2D1RectF, radius float32, bg, innerRim uint32, bw, shOff float32, isPrimary, isPressed bool, opMul float32) {
	inkColor := t.ComicInkColor()
	effSh := shOff
	if isPressed {
		effSh = 0.5
	}
	if effSh > 0.1 {
		sh := rectF(rc.Left+effSh, rc.Top+effSh, rc.Right+effSh, rc.Bottom+effSh)
		r.fillRR(sh, radius, radius, r.brush(withAlpha(t.ShadowColor, 0xE6), opMul))
	}
	box := rc
	if isPressed {
		box = rectF(rc.Left+1.0, rc.Top+1.0, rc.Right+1.0, rc.Bottom+1.0)
	}
	r.fillRR(box, radius, radius, r.brush(inkColor, opMul))
	in := rectF(box.Left+bw, box.Top+bw, box.Right-bw, box.Bottom-bw)
	if in.Right > in.Left+1.0 && in.Bottom > in.Top+1.0 {
		ir := maxf32(0.5, radius-bw*0.6)
		// Opaque base under translucent mocha tints so they read solidly over the dark chassis.
		if bg>>24 < 0xFF {
			r.fillRR(in, ir, ir, r.brush(t.HeroBg, opMul))
		}
		r.fillRR(in, ir, ir, r.brush(bg, opMul))
		hiH := minf32(2.0, (in.Bottom-in.Top)*0.25)
		loH := minf32(2.4, (in.Bottom-in.Top)*0.28)
		hiCol := uint32(0x22FFFFFF)
		if isPrimary {
			hiCol = 0x5CFFFFFF
		}
		r.fillRect(rectF(in.Left+0.5, in.Top, in.Right-0.5, in.Top+hiH), r.brush(hiCol, opMul))
		r.fillRect(rectF(in.Left+0.5, in.Bottom-loH, in.Right-0.5, in.Bottom), r.brush(0x42000000, opMul))
		if t.IsMocha && innerRim>>24 != 0 && !isPrimary {
			rim := rectF(in.Left+0.5, in.Top+0.5, in.Right-0.5, in.Bottom-0.5)
			r.drawRR(rim, ir, ir, r.brush(innerRim, opMul), 1.0, 0)
		}
	}
}

func (r *IslandRenderer) drawIconBtn(t *ThemeDef, id HitID, rc D2D1RectF, active bool, iconSz float32, hovered, pressed HitID, drawFn func(D2D1RectF, uint32)) {
	op := buttonOpacityMul(id, hovered, pressed, 0.90, 0.74)
	bg, bd, fg := t.IconBg, t.IconBorder, t.IconFg
	if active {
		bg, bd, fg = t.AccentBg, t.AccentBorder, t.AccentFg
	}
	if t.IsComic {
		r.drawComicControlBox(t, rc, 3.0, bg, bd, 1.9, 1.8, active, pressed == id, op)
	} else {
		r.drawRoundedBox(rc, 10.0, bg, bd, 1.2, op)
	}
	var off float32
	if t.IsComic && pressed == id {
		off = 1.0
	}
	cx := (rc.Left+rc.Right)*0.5 + off
	cy := (rc.Top+rc.Bottom)*0.5 + off
	drawFn(rectF(cx-iconSz*0.5, cy-iconSz*0.5, cx+iconSz*0.5, cy+iconSz*0.5), fg)
}

func (r *IslandRenderer) drawExpandedView(state *IslandState, t *ThemeDef, morph *MorphFrame, lay *expandedLayout, nowMs int64, hovered, pressed HitID) {
	if morph.ExpOpacity <= 0.005 || r.rt == 0 {
		return
	}
	isZh := state.IsZh()
	isComic := t.IsComic
	inkColor := t.ComicInkColor()

	savedTx := r.curTx
	es := float32(morph.ExpScale)
	anchorX := lay.expLeft + lay.expW*0.5
	anchorY := lay.expTop
	expTx := scaleMatrix(es, es, pt(anchorX, anchorY)).Mul(translationMatrix(0.0, float32(morph.ExpTranslateY)))
	r.setTransform(expTx.Mul(savedTx))

	// Row 0: AutoFollowBtn.
	{
		op := buttonOpacityMul(HitAutoFollowBtn, hovered, pressed, 0.92, 0.80)
		bg, fg, bd := t.ChipLockBg, t.ChipLockFg, t.ChipLockBorder
		txt := GetUIText("locked", isZh)
		if state.AutoFollow {
			bg, fg, bd = t.ChipOnBg, t.ChipOnFg, t.ChipOnBorder
			txt = GetUIText("autoFollow", isZh)
		}
		if isComic {
			r.drawComicControlBox(t, lay.autoFollowRect, 3.0, bg, bd, 1.9, 1.8, false, pressed == HitAutoFollowBtn, op)
			sz := r.measureComicText(txt, 10.5, false, 1.8, 0.9, false)
			tx := (lay.autoFollowRect.Left + lay.autoFollowRect.Right - sz.Width) * 0.5
			ty := (lay.autoFollowRect.Top + lay.autoFollowRect.Bottom - sz.Height) * 0.5
			r.drawComicText(tx, ty, txt, 10.5, false, 0xFFF6FAFF, inkColor, 1.8, 0.9, false, 0, 0)
		} else {
			r.drawRoundedBox(lay.autoFollowRect, 10.0, bg, bd, 1.2, op)
			r.drawPlainText(lay.autoFollowRect, txt, 10.5, dwriteFontWeightBold, fg,
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}
	}

	// Row 0: KeepaliveGroup.
	{
		bg, fg, bd := t.KeepOffBg, t.KeepOffFg, t.KeepOffBorder
		kaTxt := GetUIText("keepOff", isZh)
		if state.KeepaliveOn {
			bg, fg, bd = t.KeepOnBg, t.KeepOnFg, t.KeepOnBorder
			kaTxt = GetUIText("keepOn", isZh)
		}
		if isComic {
			r.drawComicControlBox(t, lay.keepGroupRect, 3.0, bg, bd, 1.9, 1.8, false, false, 1.0)
		} else {
			r.drawRoundedBox(lay.keepGroupRect, 10.0, bg, bd, 1.2, 1.0)
		}

		togOp := buttonOpacityMul(HitKeepaliveToggleBtn, hovered, pressed, 0.88, 0.72)
		if isComic {
			sz := r.measureComicText(kaTxt, 10.5, false, 1.8, 0.9, false)
			tx := lay.keepToggleRect.Left + 6.0 + ((lay.keepToggleRect.Right-lay.keepToggleRect.Left-10.0)-sz.Width)*0.5
			ty := (lay.keepToggleRect.Top + lay.keepToggleRect.Bottom - sz.Height) * 0.5
			r.drawComicText(tx, ty, kaTxt, 10.5, false, 0xFFF6FAFF, inkColor, 1.8, 0.9, false, 0, 0)
		} else {
			padRect := rectF(lay.keepToggleRect.Left+2.0, lay.keepToggleRect.Top, lay.keepToggleRect.Right, lay.keepToggleRect.Bottom)
			r.drawPlainText(padRect, kaTxt, 10.5, dwriteFontWeightBold,
				withAlpha(fg, uint8(llroundf(255.0*togOp))),
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}

		sepCol := bd
		if isComic {
			sepCol = inkColor
		}
		r.fillRect(lay.keepSepRect, r.brush(sepCol, 1))

		spinHoverR := float32(2.0)
		if !isComic {
			spinHoverR = minf32(7.0, (lay.keepMinusRect.Bottom-lay.keepMinusRect.Top)*0.5)
		}
		if hovered == HitKeepaliveMinusBtn || pressed == HitKeepaliveMinusBtn {
			hBg := uint32(0x24808080)
			if pressed == HitKeepaliveMinusBtn {
				hBg = 0x3A808080
			}
			r.fillRR(lay.keepMinusRect, spinHoverR, spinHoverR, r.brush(hBg, 1))
		}
		r.drawPlainText(lay.keepMinusRect, "−", 9.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)

		maxStr := "×" + strconv.Itoa(state.KeepaliveMax)
		r.drawPlainText(lay.keepMaxRect, maxStr, 10.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, true, false)

		if hovered == HitKeepalivePlusBtn || pressed == HitKeepalivePlusBtn {
			hBg := uint32(0x24808080)
			if pressed == HitKeepalivePlusBtn {
				hBg = 0x3A808080
			}
			r.fillRR(lay.keepPlusRect, spinHoverR, spinHoverR, r.brush(hBg, 1))
		}
		r.drawPlainText(lay.keepPlusRect, "+", 10.5, dwriteFontWeightBold, fg,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
	}

	// Row 0: right icon buttons.
	if lay.showQuotaToggle {
		r.drawIconBtn(t, HitQuotaToggleBtn, lay.quotaToggleRect, state.ShowQuota, 10.5, hovered, pressed, r.drawIconQuota)
	}
	r.drawIconBtn(t, HitHostOnlyBtn, lay.hostOnlyRect, state.HostOnly, 10.5, hovered, pressed, r.drawIconHostOnly)
	r.drawIconBtn(t, HitLockExpandBtn, lay.lockExpandRect, state.ViewMode == ViewModePinned, 10.5, hovered, pressed, r.drawIconPin)
	r.drawIconBtn(t, HitThemeBtn, lay.themeBtnRect, false, 10.5, hovered, pressed, r.drawIconTheme)
	r.drawIconBtn(t, HitRefreshBtn, lay.refreshBtnRect, false, 10.5, hovered, pressed, r.drawIconRefresh)
	r.drawIconBtn(t, HitCloseBtn, lay.closeBtnRect, false, 9.5, hovered, pressed, r.drawIconClose)

	// Row 1: HeroBox.
	wm := state.Watermark
	dotColor := watermarkPick(wm, t.CritColor, t.WarnColor, t.OkColor)
	badgeBg := watermarkPick(wm, t.CritBg, t.WarnBg, t.OkBg)
	badgeBd := watermarkPick(wm, t.CritBorder, t.WarnBorder, t.OkBorder)
	heroBd := watermarkPick(wm, t.HeroBorderCrit, t.HeroBorderWarn, t.HeroBorderOk)
	fill1 := watermarkPick(wm, t.FillCrit1, t.FillWarn1, t.FillOk1)
	fill2 := watermarkPick(wm, t.FillCrit2, t.FillWarn2, t.FillOk2)

	if isComic {
		// Borderlands .bl-spotlight box: 3 DIP radius, 2.2 DIP ink frame, left status bar, hard drop shadow.
		hb := lay.heroBoxRect
		r.fillRR(rectF(hb.Left+3.0, hb.Top+3.0, hb.Right+3.0, hb.Bottom+3.0), 3.0, 3.0, r.brush(withAlpha(t.ShadowColor, 0xEC), 1))
		r.fillRR(hb, 3.0, 3.0, r.brush(inkColor, 1))
		innerHero := rectF(hb.Left+2.2, hb.Top+2.2, hb.Right-2.2, hb.Bottom-2.2)
		r.fillRR(innerHero, 1.5, 1.5, r.brush(t.HeroBg, 1))
		r.fillRect(rectF(innerHero.Left, innerHero.Top, innerHero.Left+3.4, innerHero.Bottom), r.brush(heroBd, 1))
		rimHero := rectF(innerHero.Left+3.9, innerHero.Top+0.5, innerHero.Right-0.5, innerHero.Bottom-0.5)
		r.drawRect(rimHero, r.brush(t.Divider, 1), 1.0)
	} else {
		r.drawRoundedBox(lay.heroBoxRect, 14.0, t.HeroBg, heroBd, 1.3, 1.0)
	}

	r.drawPlainText(lay.heroLabelRect, "CONTEXT", 10.0,
		weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold),
		t.TextMuted, dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

	heroTokStr, heroPctStr := heroStrings(state)
	if isComic {
		r.drawComicText(lay.heroTokensRect.Left, lay.heroTokensRect.Top, heroTokStr, 15.5, true,
			t.ComicHeroFillColor(), inkColor, 2.8, 1.4,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), -6.0)
	} else {
		r.drawPlainText(lay.heroTokensRect, heroTokStr, 15.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignLeading, dwriteParaAlignCenter, true, false)
	}

	// PctPill + HeroPct (unboxed hero-ink numeral in comic mode).
	if isComic {
		pctFill := watermarkPick(wm, t.FillCrit2, t.FillWarn1, t.ComicHeroFillColor())
		sz := r.measureComicText(heroPctStr, 12.0, true, 2.4, 1.2, t.HasComicSecondaryShadow())
		tx := (lay.pctPillRect.Left + lay.pctPillRect.Right - sz.Width) * 0.5
		ty := (lay.pctPillRect.Top + lay.pctPillRect.Bottom - sz.Height) * 0.5
		r.drawComicText(tx, ty, heroPctStr, 12.0, true, pctFill, inkColor, 2.4, 1.2,
			t.HasComicSecondaryShadow(), t.ComicSecondaryShadowColor(), -6.0)
	} else {
		r.drawRoundedBox(lay.pctPillRect, 7.0, t.IconBg, t.Divider, 1.0, 1.0)
		r.drawPlainText(lay.pctPillRect, heroPctStr, 10.5, dwriteFontWeightBold, t.TextPrimary,
			dwriteTextAlignCenter, dwriteParaAlignCenter, true, false)
	}

	// WatermarkPill + HeroWatermark (sticker tag in comic mode).
	wmStr := watermarkText(wm, isZh)
	if isComic {
		wp := lay.wmPillRect
		r.fillRR(rectF(wp.Left+1.5, wp.Top+1.5, wp.Right+1.5, wp.Bottom+1.5), 2.5, 2.5, r.brush(inkColor, 1))
		if badgeBg>>24 < 0xFF {
			r.fillRR(wp, 2.5, 2.5, r.brush(t.HeroBg, 1))
		}
		r.drawRoundedBox(wp, 2.5, badgeBg, badgeBd, 1.6, 1.0)
		sz := r.measureComicText(wmStr, 10.0, false, 2.0, 0.9, false)
		tx := (wp.Left + wp.Right - sz.Width) * 0.5
		ty := (wp.Top + wp.Bottom - sz.Height) * 0.5
		r.drawComicText(tx, ty, wmStr, 10.0, false, 0xFFFFFDF2, inkColor, 2.0, 0.9, false, 0, 0)
	} else {
		r.drawRoundedBox(lay.wmPillRect, 7.0, badgeBg, badgeBd, 1.0, 1.0)
		r.drawPlainText(lay.wmPillRect, wmStr, 10.0, dwriteFontWeightBold, dotColor,
			dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
	}

	// Context gauge inside HeroBox.
	if isComic {
		tx := lay.heroThermRect.Left
		ty := lay.heroThermRect.Top + 1.5
		tr := lay.heroThermRect.Right
		r.fillRR(rectF(tx, ty, tr, ty+12.0), 2.5, 2.5, r.brush(inkColor, 1))
		slot := rectF(tx+2.2, ty+2.2, tr-2.2, ty+9.8)
		r.fillRect(slot, r.brush(t.TrackBg, 1))

		inW := maxf32(10.0, slot.Right-slot.Left)
		fillW := clampf(float32(morph.HeroFillW), 0.0, inW)
		if fillW > 0.3 {
			fr := rectF(slot.Left, slot.Top, slot.Left+fillW, slot.Bottom)
			if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
				r.fillRect(fr, uintptr(grad))
				grad.Release()
			}
			r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.8), r.brush(0x5CFFFFFF, 1))
			r.fillRect(rectF(fr.Left, fr.Bottom-1.8, fr.Right, fr.Bottom), r.brush(0x4C000000, 1))
			if fillW < inW-1.2 {
				r.fillRect(rectF(fr.Right, slot.Top, minf32(slot.Right, fr.Right+2.0), slot.Bottom), r.brush(inkColor, 1))
			}
		}
		for sxDiv := slot.Left + 18.0; sxDiv < slot.Right-3.0; sxDiv += 18.0 {
			r.fillRect(rectF(sxDiv, slot.Top, sxDiv+1.8, slot.Bottom), r.brush(0x64000000, 1))
		}
	} else {
		tx := lay.heroThermRect.Left
		ty := lay.heroThermRect.Top
		tr := lay.heroThermRect.Right
		tcy := ty + 8.5

		// HeroTrack: x+11..tr, h=10, right radius 5, border 0,1.3,1.3,1.3.
		r.drawRightRoundedRect(rectF(tx+11.0, ty+3.5, tr, ty+13.5), 5.0, r.brush(t.TrackBg, 1), r.strokeBrushOf(t.TrackBorder, 1), 1.3, false)

		bc := pt(tx+8.0, tcy)
		r.fillEllipse(bc, 7.35, 7.35, r.brush(t.TrackBg, 1))
		r.drawEllipse(bc, 7.35, 7.35, r.brush(t.TrackBorder, 1), 1.3)

		inL := tx + 12.0
		inR := tr - 1.3
		inW := maxf32(10.0, inR-inL)
		fillW := clampf(float32(morph.HeroFillW), 0.0, inW)
		if fillW > 0.2 {
			fr := rectF(inL, ty+4.8, inL+fillW, ty+12.2)
			if grad := r.createHGrad(fr, fill1, fill2); grad != 0 {
				r.drawRightRoundedRect(fr, 3.7, uintptr(grad), 0, 0.0, true)
				grad.Release()
			}
		}

		r.fillRect(rectF(tx+9.0, ty+4.8, tx+16.0, ty+12.2), r.brush(fill1, 1))
		r.fillEllipse(bc, 6.6, 6.6, r.brush(fill1, 1))
		r.fillEllipse(pt(tx+6.0, ty+5.2), 2.0, 2.0, r.brush(0xB8FFFFFF, 1))
		if tr-tx > 24.0 {
			r.fillRR(rectF(tx+14.0, ty+5.4, tr-5.0, ty+7.0), 0.8, 0.8, r.brush(0x48FFFFFF, 1))
		}

		// 7 ticks across 8 equal columns inside (tx+12 .. tr-2, y=ty+3.5).
		tickAreaL := tx + 12.0
		tickAreaW := maxf32(16.0, (tr-2.0)-tickAreaL)
		colW := tickAreaW / 8.0
		tickTop := ty + 3.5
		ticks := [7]struct {
			idx  int
			w, h float32
			col  uint32
		}{
			{1, 1.0, 3.2, t.TickNormal},
			{2, 1.2, 5.0, t.TickNormal},
			{3, 1.0, 3.2, t.TickNormal},
			{4, 1.2, 5.5, t.TickNormal},
			{5, 1.0, 3.2, t.TickNormal},
			{6, 1.4, 6.0, t.TickWarn},
			{7, 1.4, 5.5, t.TickCrit},
		}
		for _, tk := range ticks {
			rx := tickAreaL + colW*float32(tk.idx)
			r.fillRect(rectF(rx-tk.w, tickTop, rx, tickTop+tk.h), r.brush(tk.col, 1))
		}
	}

	if lay.showSubtitle {
		r.drawPlainText(lay.subtitleRect, state.FormatSubtitleText(), 9.5, dwriteFontWeightMedium,
			t.TextMuted, dwriteTextAlignLeading, dwriteParaAlignCenter, false, true)
	}

	// Row 2: prompt cache TTL.
	{
		liveTTL := state.ComputeLiveTTL(nowMs)
		ttlColor := ttlColorFor(t, liveTTL)
		ttlBarCol := t.TTLBarOk
		if liveTTL <= 45 {
			ttlBarCol = t.TTLBarCrit
		} else if liveTTL <= 90 {
			ttlBarCol = t.TTLBarWarn
		}

		tw := weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold)
		r.drawPlainText(lay.ttlHeaderRect, GetUIText("ttlTitle", isZh), 10.5, tw, t.TextMuted,
			dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

		var kaDesc string
		if state.KeepaliveOn {
			pfx := "Warm "
			if isZh {
				pfx = "保活 "
			}
			kaDesc = pfx + strconv.Itoa(state.KeepaliveUsed) + "/" + strconv.Itoa(state.KeepaliveMax)
		} else if isZh {
			kaDesc = "保活关"
		} else {
			kaDesc = "Warm OFF"
		}
		var ttlValStr string
		switch {
		case liveTTL < 0:
			ttlValStr = GetUIText("ttlCold", isZh) + " · " + kaDesc
		case liveTTL == 0:
			ttlValStr = GetUIText("ttlExpired", isZh) + " · " + kaDesc
		default:
			remLabel := FormatTTL(liveTTL) + " left"
			if isZh {
				remLabel = "剩 " + FormatTTL(liveTTL)
			}
			ttlValStr = remLabel + " · " + kaDesc
		}
		r.drawPlainText(lay.ttlHeaderRect, ttlValStr, 10.5, tw, ttlColor,
			dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)

		if isComic {
			tt := lay.ttlTrackRect
			cTrk := rectF(tt.Left, tt.Top-0.5, tt.Right, tt.Bottom+0.8)
			r.fillRR(cTrk, 2.0, 2.0, r.brush(inkColor, 1))
			cSlot := rectF(cTrk.Left+1.6, cTrk.Top+1.6, cTrk.Right-1.6, cTrk.Bottom-1.6)
			r.fillRect(cSlot, r.brush(t.TrackBg, 1))
			innerW := maxf32(0.0, cSlot.Right-cSlot.Left)
			fillW := clampf(float32(morph.TTLFillW), 0.0, innerW)
			if fillW > 0.2 {
				fr := rectF(cSlot.Left, cSlot.Top, cSlot.Left+fillW, cSlot.Bottom)
				r.fillRect(fr, r.brush(ttlBarCol, 1))
				r.fillRect(rectF(fr.Left, fr.Top, fr.Right, fr.Top+1.2), r.brush(0x52FFFFFF, 1))
				if fillW < innerW-1.0 {
					r.fillRect(rectF(fr.Right, cSlot.Top, minf32(cSlot.Right, fr.Right+1.5), cSlot.Bottom), r.brush(inkColor, 1))
				}
			}
		} else {
			r.drawRoundedBox(lay.ttlTrackRect, 2.75, t.TrackBg, t.TrackBorder, 1.0, 1.0)
			innerL := lay.ttlTrackRect.Left + 1.0
			innerW := maxf32(0.0, (lay.ttlTrackRect.Right-1.0)-innerL)
			fillW := clampf(float32(morph.TTLFillW), 0.0, innerW)
			if fillW > 0.2 {
				r.fillRR(rectF(innerL, lay.ttlTrackRect.Top+1.0, innerL+fillW, lay.ttlTrackRect.Bottom-1.0), 2.0, 2.0, r.brush(ttlBarCol, 1))
			}
		}
	}

	// Row 3: quota row.
	if lay.showQuotaRow {
		qOp := float32(1.0)
		if state.QuotaRefreshing {
			qOp = 0.72
		}
		if pressed == HitQuotaRow {
			qOp *= 0.85
		}
		if isComic {
			r.drawComicControlBox(t, lay.quotaRowRect, 3.0, t.HeroBg, t.Divider, 1.9, 2.0, false, pressed == HitQuotaRow, qOp)
		} else {
			r.drawRoundedBox(lay.quotaRowRect, 10.0, t.HeroBg, t.Divider, 1.0, qOp)
		}

		drawQuotaCol := func(col D2D1RectF, label string, pct int, resetMs int64, lvl string) {
			if pct < 0 {
				return
			}
			colW := col.Right - col.Left
			hdrH := maxf32(12.0, (col.Bottom-col.Top)-8.0)
			hdrRect := rectF(col.Left, col.Top, col.Right, col.Top+hdrH)

			r.drawPlainText(hdrRect, label, 9.5, dwriteFontWeightBold, t.TextMuted,
				dwriteTextAlignLeading, dwriteParaAlignCenter, false, false)

			cd := FormatQuotaCountdown(resetMs, pct, nowMs, isZh)
			valStr := strconv.Itoa(pct) + "%"
			if cd != "" {
				valStr += " · " + cd
			}
			fg := watermarkPick(lvl, t.CritColor, t.WarnColor, t.TextPrimary)
			bar := watermarkPick(lvl, t.TTLBarCrit, t.TTLBarWarn, t.TTLBarOk)
			r.drawPlainText(hdrRect, valStr, 9.5, weightFor(isComic, dwriteFontWeightHeavy, dwriteFontWeightBold), fg,
				dwriteTextAlignTrailing, dwriteParaAlignCenter, true, false)

			trk := rectF(col.Left, col.Bottom-4.5, col.Right, col.Bottom)
			trkR, trkBd, trkBw, inset, barR := float32(2.25), t.TrackBorder, float32(0.8), float32(0.8), float32(1.5)
			if isComic {
				trkR, trkBd, trkBw, inset, barR = 1.5, inkColor, 1.3, 1.3, 0.5
			}
			r.drawRoundedBox(trk, trkR, t.TrackBg, trkBd, trkBw, qOp)
			tw := maxf32(4.0, colW-inset*2.0)
			fw := maxf32(2.0, roundf(tw*float32(pct)/100.0))
			fw = minf32(fw, tw)
			r.fillRR(rectF(trk.Left+inset, trk.Top+inset, trk.Left+inset+fw, trk.Bottom-inset), barR, barR, r.brush(bar, qOp))
		}

		drawQuotaCol(lay.quota5hColRect, GetUIText("quota5h", isZh), state.Quota5hPct, state.Quota5hResetAtMs, state.Quota5hLevel)
		drawQuotaCol(lay.quotaWkColRect, GetUIText("quotaWk", isZh), state.QuotaWkPct, state.QuotaWkResetAtMs, state.QuotaWkLevel)
	}

	// Row 4: quick handoff action buttons.
	drawActionBtn := func(id HitID, fid FlashButtonID, rc D2D1RectF, defText string, isPrimary bool, bg, fg, bd uint32) {
		op := buttonOpacityMul(id, hovered, pressed, 0.92, 0.80)
		if isComic {
			r.drawComicControlBox(t, rc, 3.0, bg, bd, 2.2, 2.4, isPrimary, pressed == id, op)
		} else {
			r.drawRoundedBox(rc, 12.0, bg, bd, 1.3, op)
		}
		txt := defText
		if state.FlashedBtn == fid && state.FlashText != "" {
			txt = state.FlashText
		}
		if isComic {
			var off float32
			if pressed == id {
				off = 1.0
			}
			st, sh, cFill := float32(2.1), float32(1.0), uint32(0xFFF6FAFF)
			if isPrimary {
				st, sh, cFill = 2.4, 1.2, 0xFFFFFDF2
			}
			sz := r.measureComicText(txt, 11.0, false, st, sh, false)
			tx := (rc.Left+rc.Right-sz.Width)*0.5 + off
			ty := (rc.Top+rc.Bottom-sz.Height)*0.5 + off
			r.drawComicText(tx, ty, txt, 11.0, false, cFill, inkColor, st, sh, false, 0, 0)
		} else {
			r.drawPlainText(rc, txt, 11.0, dwriteFontWeightBold, fg,
				dwriteTextAlignCenter, dwriteParaAlignCenter, false, false)
		}
	}

	drawActionBtn(HitCopyPromptBtn, FlashButtonCopyPrompt, lay.copyPromptRect,
		GetUIText("copyPrompt", isZh), true, t.AccentBg, t.AccentFg, t.AccentBorder)
	drawActionBtn(HitCopyBriefBtn, FlashButtonCopyBrief, lay.copyBriefRect,
		GetUIText("copyBrief", isZh), false, t.SecBtnBg, t.SecBtnFg, t.SecBtnBorder)
	drawActionBtn(HitCopyCompactBtn, FlashButtonCopyCompact, lay.copyCompactRect,
		GetUIText("copyCompact", isZh), false, t.SecBtnBg, t.SecBtnFg, t.SecBtnBorder)

	r.setTransform(savedTx)
}

// RenderFrame draws one complete frame into the DIB surface.
func (r *IslandRenderer) RenderFrame(state *IslandState, morph MorphFrame, nowMs int64, hovered, pressed HitID) bool {
	if r.dibBits == nil {
		return false
	}
	if !r.ensureRenderTarget() {
		return false
	}

	t := state.CurrentTheme()
	drawExpanded := morph.ExpOpacity > 0.005
	lay := defaultExpandedLayout()
	r.hitRects = r.hitRects[:0]
	if drawExpanded {
		lay = r.buildExpandedLayout(state, &t)
		add := func(id HitID, rc D2D1RectF, hand bool) {
			r.hitRects = append(r.hitRects, HitRect{ID: id, Rect: rc, IsHandCursor: hand})
		}
		add(HitAutoFollowBtn, lay.autoFollowRect, true)
		add(HitKeepaliveToggleBtn, lay.keepToggleRect, true)
		add(HitKeepaliveMinusBtn, lay.keepMinusRect, true)
		add(HitKeepalivePlusBtn, lay.keepPlusRect, true)
		if lay.showQuotaToggle {
			add(HitQuotaToggleBtn, lay.quotaToggleRect, true)
		}
		add(HitHostOnlyBtn, lay.hostOnlyRect, true)
		add(HitLockExpandBtn, lay.lockExpandRect, true)
		add(HitThemeBtn, lay.themeBtnRect, true)
		add(HitRefreshBtn, lay.refreshBtnRect, true)
		add(HitCloseBtn, lay.closeBtnRect, true)
		if lay.showSubtitle {
			add(HitSubtitle, lay.subtitleRect, false)
		}
		if lay.showQuotaRow {
			add(HitQuotaRow, lay.quotaRowRect, true)
		}
		add(HitCopyPromptBtn, lay.copyPromptRect, true)
		add(HitCopyBriefBtn, lay.copyBriefRect, true)
		add(HitCopyCompactBtn, lay.copyCompactRect, true)
	}

	r.viewOpacity = 1.0
	r.rt.BeginDraw()
	r.setTransform(identityMatrix())
	r.sc.color = D2D1ColorF{}
	r.rt.Clear(&r.sc.color)

	sx := float32(morph.ShellLeft)
	sy := float32(morph.ShellTop)
	sw := float32(morph.ShellW)
	sh := float32(morph.ShellH)
	sr := float32(morph.ShellR)

	// 1. Vector drop shadow (hard offset comic ink shadow, or 3-layer soft shadow).
	bw := maxf32(0.5, float32(t.BorderThick))
	morphT := clampf((sr-18.0)/4.0, 0.0, 1.0)
	comicChamfer := 9.0 + 4.0*morphT

	if sw > 2.0 && sh > 2.0 {
		if t.IsComic {
			shOff := 3.5 + 1.0*morphT
			if t.IsMocha {
				kiss := rectF(sx+shOff+1.0, sy+shOff+1.0, sx+sw+shOff+1.0, sy+sh+shOff+1.0)
				if geo := r.buildChamferedGeometry(kiss, comicChamfer); geo != 0 {
					r.rt.FillGeometry(uintptr(geo), r.brush(withAlpha(t.AccentBg, 0xCC), 1))
					geo.Release()
				}
			}
			shRect := rectF(sx+shOff, sy+shOff, sx+sw+shOff, sy+sh+shOff)
			if geo := r.buildChamferedGeometry(shRect, comicChamfer); geo != 0 {
				r.rt.FillGeometry(uintptr(geo), r.brush(withAlpha(t.ShadowColor, 0xF0), 1))
				geo.Release()
			}
		} else {
			a1, a2, a3 := shadowAlphas(t.ShadowOpacity)
			r.fillRR(rectF(sx-7.0, sy-2.0, sx+sw+7.0, sy+sh+12.0), sr+7.0, sr+7.0, r.brush(withAlpha(t.ShadowColor, a3), 1))
			r.fillRR(rectF(sx-4.0, sy-0.5, sx+sw+4.0, sy+sh+7.5), sr+4.0, sr+4.0, r.brush(withAlpha(t.ShadowColor, a2), 1))
			r.fillRR(rectF(sx-1.5, sy+0.5, sx+sw+1.5, sy+sh+3.5), sr+1.5, sr+1.5, r.brush(withAlpha(t.ShadowColor, a1), 1))
		}
	}

	// 2. Shell background, top hazard bar and border.
	if sw > 2.0 && sh > 2.0 {
		half := bw * 0.5
		shellRect := rectF(sx+half, sy+half, sx+sw-half, sy+sh-half)
		if t.IsComic {
			outerC := maxf32(1.0, comicChamfer-half)
			if shellGeo := r.buildChamferedGeometry(shellRect, outerC); shellGeo != 0 {
				r.rt.FillGeometry(uintptr(shellGeo), r.brush(t.ShellBg, 1))

				innerShell := rectF(sx+bw, sy+bw, sx+sw-bw, sy+sh-bw)
				innerC := maxf32(1.0, comicChamfer-bw)
				hzH := 3.2 + 1.4*morphT
				r.drawComicHazardStripe(innerShell, innerC, hzH, t.ComicStripeColorA(), t.ComicStripeColorB(), t.ComicInkColor())

				structRect := rectF(sx+bw+0.5, sy+bw+0.5, sx+sw-bw-0.5, sy+sh-bw-0.5)
				if structGeo := r.buildChamferedGeometry(structRect, maxf32(1.0, comicChamfer-bw-0.5)); structGeo != 0 {
					r.rt.DrawGeometry(uintptr(structGeo), r.strokeBrushOf(t.Divider, 1), 1.0, 0)
					structGeo.Release()
				}
				r.rt.DrawGeometry(uintptr(shellGeo), r.strokeBrushOf(t.ComicShellInkBorder(), 1), bw, 0)
				shellGeo.Release()
			}
		} else {
			rr := maxf32(0.0, sr-half)
			r.fillRR(shellRect, rr, rr, r.brush(t.ShellBg, 1))
			r.drawRR(shellRect, rr, rr, r.brush(t.ShellBorder, 1), bw, 0)
		}
	}

	// 3. Axis-aligned clip + per-view alpha (no software layer allocation).
	needClip := (morph.PillOpacity > 0.005 && morph.ExpOpacity > 0.005) ||
		(drawExpanded && (sw < 349.0 || sh < lay.totalH+20.0)) ||
		(!drawExpanded && sw < 268.0)
	if needClip {
		r.sc.rect = rectF(sx+bw, sy+bw, sx+bw+maxf32(1.0, sw-bw*2.0), sy+bw+maxf32(1.0, sh-bw*2.0))
		r.rt.PushAxisAlignedClip(&r.sc.rect, d2d1AntialiasAliased)
	}

	if morph.PillOpacity > 0.005 {
		r.viewOpacity = clampf(float32(morph.PillOpacity), 0.0, 1.0)
		r.drawPillView(state, &t, &morph, nowMs)
	}
	if drawExpanded {
		r.viewOpacity = clampf(float32(morph.ExpOpacity), 0.0, 1.0)
		r.drawExpandedView(state, &t, &morph, &lay, nowMs, hovered, pressed)
	}
	r.viewOpacity = 1.0

	if needClip {
		r.rt.PopAxisAlignedClip()
	}

	if hr := r.rt.EndDraw(); failed(uintptr(hr)) {
		r.noteHR(hr)
		r.pillStaticReady = false
		if hr == d2dErrRecreateTarget {
			r.releaseRenderTarget()
		}
		return false
	}
	r.pillStaticReady = !drawExpanded && morph.PillOpacity >= 0.995 && morph.ExpOpacity <= 0.005
	return true
}

// CanRenderBusyHaloOnly reports whether the last frame was a static compact
// pill of the same stage size, so only the halo patch needs repainting.
func (r *IslandRenderer) CanRenderBusyHaloOnly(stageDipW, stageDipH int, dpi uint32) bool {
	if !r.pillStaticReady || r.dibBits == nil || r.memDC == 0 || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	return r.stageDipW == stageDipW && r.stageDipH == stageDipH && r.dpi == dpi
}

// RenderBusyHaloOnly repaints only the status-dot halo patch directly in the
// DIB without Direct2D, analytically matching the D2D rendering.
func (r *IslandRenderer) RenderBusyHaloOnly(state *IslandState, morph MorphFrame) bool {
	if !r.pillStaticReady || r.dibBits == nil || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	t := state.CurrentTheme()
	dotColor := watermarkPick(state.Watermark, t.CritColor, t.WarnColor, t.OkColor)
	baseBg := ComputePillInteriorBg(t)

	scale := float32(r.dpi) / 96.0
	cx := 85.5 * scale
	cy := 30.0 * scale
	dotR := float32(3.75)
	haloBase := float32(5.5)
	if t.IsComic {
		dotR = 3.85
		haloBase = 6.2
	}
	dotR *= scale
	inkR := 5.15 * scale
	haloR := haloBase * float32(morph.HaloScale) * scale
	haloOp := float32(math.Max(0.0, math.Min(1.0, morph.HaloOpacity)))
	inkCol := t.ComicInkColor()

	patchR := int(ceilf(9.2*scale)) + 1
	minX := max(0, int(floorf(cx))-patchR)
	maxXLimit := min(r.pixelW-1, int(floorf(95.5*scale))-1)
	maxX := min(maxXLimit, int(ceilf(cx))+patchR)
	minY := max(0, int(floorf(cy))-patchR)
	maxY := min(r.pixelH-1, int(ceilf(cy))+patchR)
	if minX > maxX || minY > maxY {
		return false
	}

	pixels := r.DibPixels()
	stride := r.pixelW * 4
	const invSqrt2 = float32(0.70710678)

	for y := minY; y <= maxY; y++ {
		dy := (float32(y) + 0.5) - cy
		row := y * stride
		for x := minX; x <= maxX; x++ {
			dx := (float32(x) + 0.5) - cx
			var dist float32
			if t.IsComic {
				dist = (absf(dx) + absf(dy)) * invSqrt2
			} else {
				dist = float32(math.Sqrt(float64(dx*dx + dy*dy)))
			}
			out := baseBg

			if haloOp > 0.005 {
				effHaloR := haloR
				if t.IsComic {
					effHaloR = haloR * invSqrt2
				}
				if cov := clampf(effHaloR+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, dotColor, haloOp*cov)
				}
			}

			if t.IsComic {
				if cov := clampf((inkR*invSqrt2)+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, inkCol, cov)
				}
				if cov := clampf((dotR*invSqrt2)+0.5-dist, 0.0, 1.0); cov > 0.0 {
					out = sourceOverStraight(out, dotColor, cov)
				}
			} else if cov := clampf(dotR+0.5-dist, 0.0, 1.0); cov > 0.0 {
				out = sourceOverStraight(out, dotColor, cov)
			}

			i := row + x*4
			pixels[i+0] = floatToByte(out.B)
			pixels[i+1] = floatToByte(out.G)
			pixels[i+2] = floatToByte(out.R)
			pixels[i+3] = floatToByte(out.A)
		}
	}
	return true
}

// PresentToLayeredWindow pushes the surface to a WS_EX_LAYERED window.
func (r *IslandRenderer) PresentToLayeredWindow(hwnd uintptr, winX, winY int) bool {
	if hwnd == 0 || r.memDC == 0 || r.pixelW <= 0 || r.pixelH <= 0 {
		return false
	}
	return UpdateLayeredWindow(hwnd, r.memDC, winX, winY, r.pixelW, r.pixelH)
}

// SurfaceImage copies the premultiplied BGRA surface into an image.RGBA,
// which uses the same premultiplied-alpha convention.
func (r *IslandRenderer) SurfaceImage() *image.RGBA {
	px := r.DibPixels()
	if px == nil {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, r.pixelW, r.pixelH))
	for i := 0; i+3 < len(px); i += 4 {
		img.Pix[i+0] = px[i+2]
		img.Pix[i+1] = px[i+1]
		img.Pix[i+2] = px[i+0]
		img.Pix[i+3] = px[i+3]
	}
	return img
}

// SaveSurfaceToPNG writes the current surface as a straight-alpha PNG.
func (r *IslandRenderer) SaveSurfaceToPNG(path string) error {
	if path == "" {
		return fmt.Errorf("islandwin: empty PNG path")
	}
	img := r.SurfaceImage()
	if img == nil {
		return fmt.Errorf("islandwin: no surface to save")
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// HitTest maps a stage DIP position to the control under it.
func (r *IslandRenderer) HitTest(dipX, dipY float32, morph MorphFrame) HitID {
	inShell := dipX >= float32(morph.ShellLeft) &&
		dipX <= float32(morph.ShellLeft+morph.ShellW) &&
		dipY >= float32(morph.ShellTop) &&
		dipY <= float32(morph.ShellTop+morph.ShellH)
	if !inShell {
		return HitNone
	}
	if morph.ExpHitVisible {
		for _, hr := range r.hitRects {
			if dipX >= hr.Rect.Left && dipX <= hr.Rect.Right && dipY >= hr.Rect.Top && dipY <= hr.Rect.Bottom {
				return hr.ID
			}
		}
	}
	return HitShell
}

// IsHandCursorHit reports whether id shows the hand cursor.
func (r *IslandRenderer) IsHandCursorHit(id HitID) bool {
	return id != HitNone && id != HitShell && id != HitSubtitle
}

// GetControlRect returns the DIP rectangle of an expanded control.
func (r *IslandRenderer) GetControlRect(id HitID) (D2D1RectF, bool) {
	for _, hr := range r.hitRects {
		if hr.ID == id {
			return hr.Rect, true
		}
	}
	return D2D1RectF{}, false
}

// GetTooltipText returns the tooltip for id ("" for none).
func (r *IslandRenderer) GetTooltipText(id HitID, state *IslandState) string {
	isZh := state.IsZh()
	followPrefix := func() string {
		if state.AutoFollow {
			return GetUIText("followPrefix", isZh)
		}
		return GetUIText("lockedPrefix", isZh)
	}
	pick := func(cond bool, on, off string) string {
		if cond {
			return GetUIText(on, isZh)
		}
		return GetUIText(off, isZh)
	}
	switch id {
	case HitShell:
		if !state.Expanded {
			if tip := state.FormatConvTipLabel(); tip != "" {
				return followPrefix() + tip
			}
		}
		return ""
	case HitAutoFollowBtn:
		base := GetUIText("tipAuto", isZh)
		if tip := state.FormatConvTipLabel(); tip != "" {
			return followPrefix() + tip + "\r\n" + base
		}
		return base
	case HitKeepaliveToggleBtn:
		return GetUIText("tipKeep", isZh)
	case HitKeepaliveMinusBtn:
		return GetUIText("tipKeepMinus", isZh)
	case HitKeepalivePlusBtn:
		return GetUIText("tipKeepPlus", isZh)
	case HitQuotaToggleBtn:
		return pick(state.ShowQuota, "tipQuotaToggleOn", "tipQuotaToggleOff")
	case HitHostOnlyBtn:
		return pick(state.HostOnly, "tipHostOnlyOn", "tipHostOnlyOff")
	case HitLockExpandBtn:
		return GetUIText("tipLock", isZh)
	case HitThemeBtn:
		return GetUIText("tipTheme", isZh)
	case HitRefreshBtn:
		return GetUIText("tipRefresh", isZh)
	case HitCloseBtn:
		return GetUIText("tipClose", isZh)
	case HitSubtitle:
		return state.FormatSubtitleText()
	case HitQuotaRow:
		return pick(state.QuotaRefreshing, "tipQuotaBusy", "tipQuota")
	case HitCopyPromptBtn:
		return GetUIText("tipCopyPrompt", isZh)
	case HitCopyBriefBtn:
		return GetUIText("tipCopyBrief", isZh)
	case HitCopyCompactBtn:
		return GetUIText("tipCopyCompact", isZh)
	}
	return ""
}
