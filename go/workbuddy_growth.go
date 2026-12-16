package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/omc-community/omc-workbuddy-oauth/automation"
)

const (
	wbTravelStatusPath   = "/activity/growth/buddy/travel/status"
	wbTravelConfigPath   = "/activity/growth/buddy/travel/config"
	wbTravelClaimPath    = "/activity/growth/buddy/travel/claim"
	wbTravelDepartPath   = "/activity/growth/buddy/travel/depart"
	wbStreakPath         = "/activity/growth/streak"
	wbHeatmapPath        = "/activity/growth/heatmap"
	wbMakeupUsePath      = "/activity/growth/makeup-cards/use"
	wbRedeemSummaryPath  = "/activity/growth/redeem/summary"
	wbRedeemPath         = "/activity/growth/redeem"
	wbLotteryChancesPath = "/activity/growth/lottery/chances"
	wbLotterySummaryPath = "/activity/growth/lottery/summary"
	wbLotteryDrawPath    = "/activity/growth/lottery/draw"
	wbGiftStatusPath     = "/billing/meter/check-gift-claimed"
	wbGiftClaimPath      = "/billing/meter/claim-gift"
	wbCompStatusPath     = "/billing/meter/compensation-status"
	wbCompClaimPath      = "/billing/meter/claim-compensation"
)

type wbGrowthDetails struct {
	Actions       []string       `json:"actions,omitempty"`
	Warnings      []string       `json:"warnings,omitempty"`
	CreditsGained int64          `json:"credits_gained,omitempty"`
	EnergyGained  int64          `json:"energy_gained,omitempty"`
	Travel        map[string]any `json:"travel,omitempty"`
	Redeemed      []string       `json:"redeemed,omitempty"`
	Makeup        string         `json:"makeup,omitempty"`
	LotteryDraws  int            `json:"lottery_draws,omitempty"`
}

func clientToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		now := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]), hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))
}

func isAuthFatal(err error) bool {
	if err == nil {
		return false
	}
	var expired *expiredError
	if errors.As(err, &expired) {
		return true
	}
	return statusOf(err) == http.StatusUnauthorized
}

func isBenignBusinessErr(err error, markers ...string) bool {
	if err == nil {
		return false
	}
	var wbErr *wbError
	if !errors.As(err, &wbErr) {
		return false
	}
	if wbErr.Status >= 500 {
		return false
	}
	if wbErr.Status < 400 {
		return false
	}
	msg := strings.ToLower(wbErr.Message)
	for _, marker := range markers {
		if strings.Contains(msg, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

func (d *wbGrowthDetails) warnf(format string, args ...any) {
	d.Warnings = append(d.Warnings, fmt.Sprintf(format, args...))
}

func (s *wbAutomationSession) runGrowth(ctx context.Context) (automation.Result, error) {
	details := &wbGrowthDetails{}
	steps := []struct {
		name string
		run  func(context.Context, *wbGrowthDetails) error
	}{
		{"travel", s.stepTravel},
		{"gift", s.stepGift},
		{"compensation", s.stepCompensation},
		{"makeup", s.stepMakeup},
		{"redeem", s.stepRedeem},
		{"lottery", s.stepLottery},
	}
	for _, step := range steps {
		if ctx.Err() != nil {
			return automation.Result{}, ctx.Err()
		}
		if err := step.run(ctx, details); err != nil {
			if isAuthFatal(err) || ctx.Err() != nil {
				return automation.Result{}, err
			}
			details.warnf("%s: %v", step.name, err)
		}
	}
	parts := make([]string, 0, 4)
	if len(details.Actions) > 0 {
		parts = append(parts, strings.Join(details.Actions, "；"))
	} else {
		parts = append(parts, "暂无可领取奖励")
	}
	if len(details.Warnings) > 0 {
		parts = append(parts, fmt.Sprintf("%d 项子步骤异常", len(details.Warnings)))
	}
	return automation.Result{
		Status:  automation.StatusOK,
		Summary: "成长中心：" + strings.Join(parts, "，"),
		Credits: float64(details.CreditsGained),
		Details: details,
	}, nil
}

func (s *wbAutomationSession) stepTravel(ctx context.Context, d *wbGrowthDetails) error {
	res, err := s.growthCall(ctx, http.MethodGet, wbTravelStatusPath, nil)
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		if statusOf(err) == http.StatusBadRequest || statusOf(err) == http.StatusForbidden || statusOf(err) == http.StatusNotFound {
			d.Travel = map[string]any{"available": false}
			return nil
		}
		return err
	}
	tm := decodeObject(res.Data)
	state := strings.ToLower(firstJSONString(tm, "state"))
	dailyLimit, _ := mapBool(tm, "daily_limit_reached")
	recordID, _ := mapInt64(tm, "record_id")
	d.Travel = map[string]any{"state": state, "daily_limit_reached": dailyLimit, "record_id": recordID}

	if state == "arrived" && recordID != 0 {
		claim, claimErr := s.growthCall(ctx, http.MethodPost, wbTravelClaimPath, map[string]any{"record_id": recordID})
		if claimErr != nil {
			if isAuthFatal(claimErr) {
				return claimErr
			}
			d.warnf("领取旅行奖励失败: %v", claimErr)
		} else {
			reward, _ := mapInt64(decodeObject(claim.Data), "reward_credit")
			if reward == 0 {
				reward, _ = mapInt64(claim.Top, "reward_credit")
			}
			d.CreditsGained += reward
			d.Travel["reward_credit"] = reward
			d.Actions = append(d.Actions, fmt.Sprintf("领取 Buddy 旅行奖励 +%d 积分", reward))
			state = "idle"
			d.Travel["state"] = "idle"
		}
	}
	if state == "idle" && !dailyLimit {
		locationID := int64(4)
		if cfgRes, cfgErr := s.growthCall(ctx, http.MethodGet, wbTravelConfigPath, nil); cfgErr == nil {
			var rows []json.RawMessage
			if json.Unmarshal(decodeObject(cfgRes.Data)["locations"], &rows) == nil {
				for _, row := range rows {
					if id, ok := mapInt64(decodeObject(row), "id"); ok && id > 0 {
						locationID = id
						break
					}
				}
			}
		}
		if _, departErr := s.growthCall(ctx, http.MethodPost, wbTravelDepartPath, map[string]any{"location_id": locationID}); departErr != nil {
			if isAuthFatal(departErr) {
				return departErr
			}
			d.warnf("派出 Buddy 旅行失败: %v", departErr)
		} else {
			d.Travel["state"] = "traveling"
			d.Actions = append(d.Actions, fmt.Sprintf("派出 Buddy 旅行（地点 %d）", locationID))
		}
	} else if state == "traveling" {
		d.Travel["note"] = "traveling"
	}
	return nil
}

func (s *wbAutomationSession) claimBenefit(ctx context.Context, name, statusPath, claimPath string, d *wbGrowthDetails) error {
	statusRes, err := s.billingCall(ctx, http.MethodPost, statusPath, map[string]any{})
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		return nil // unavailable or not applicable for this account
	}
	sm := decodeObject(statusRes.Data)
	if len(sm) == 0 {
		sm = statusRes.Top
	}
	active, hasActive := mapBool(sm, "active")
	claimed, hasClaimed := mapBool(sm, "claimed", "is_claimed")
	creditNum, _ := mapInt64(sm, "credit_num", "creditNum", "credit", "amount")
	if hasClaimed && claimed {
		return nil
	}
	if hasActive && !active {
		return nil
	}
	claimRes, err := s.billingCall(ctx, http.MethodPost, claimPath, map[string]any{})
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		if isBenignBusinessErr(err, "已领", "already", "not active", "no ", "not found") {
			return nil
		}
		if statusOf(err) >= 400 && statusOf(err) < 500 {
			return nil
		}
		return err
	}
	cm := decodeObject(claimRes.Data)
	credit, ok := mapInt64(cm, "credit", "credit_num", "amount")
	if !ok || credit == 0 {
		credit, _ = mapInt64(claimRes.Top, "credit", "credit_num", "amount")
	}
	if credit == 0 {
		credit = creditNum
	}
	d.CreditsGained += credit
	if credit > 0 {
		d.Actions = append(d.Actions, fmt.Sprintf("领取%s +%d 积分", name, credit))
	} else {
		d.Actions = append(d.Actions, fmt.Sprintf("领取%s", name))
	}
	return nil
}

func (s *wbAutomationSession) stepGift(ctx context.Context, d *wbGrowthDetails) error {
	return s.claimBenefit(ctx, "新手礼包", wbGiftStatusPath, wbGiftClaimPath, d)
}

func (s *wbAutomationSession) stepCompensation(ctx context.Context, d *wbGrowthDetails) error {
	return s.claimBenefit(ctx, "补偿积分", wbCompStatusPath, wbCompClaimPath, d)
}

func makeupCardBalance(data map[string]json.RawMessage) int64 {
	raw, ok := data["makeup_cards"]
	if !ok {
		return 0
	}
	if n, ok := rawInt64(raw); ok {
		return n
	}
	m := decodeObject(raw)
	if n, ok := mapInt64(m, "balance", "count", "remaining"); ok {
		return n
	}
	return 0
}

func (s *wbAutomationSession) stepMakeup(ctx context.Context, d *wbGrowthDetails) error {
	loc := s.env.Location
	if loc == nil {
		loc = time.Local
	}
	yesterday := s.env.Now.In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	hmRes, err := s.growthCall(ctx, http.MethodGet, wbHeatmapPath, nil)
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		return nil
	}
	var cells []json.RawMessage
	_ = json.Unmarshal(decodeObject(hmRes.Data)["cells"], &cells)
	missed := false
	found := false
	for _, raw := range cells {
		cm := decodeObject(raw)
		date := firstJSONString(cm, "date")
		if len(date) >= 10 && date[:10] == yesterday {
			found = true
			score, _ := mapInt64(cm, "score", "count")
			missed = score == 0
			break
		}
	}
	if !found || !missed {
		return nil
	}
	streakRes, err := s.growthCall(ctx, http.MethodGet, wbStreakPath, nil)
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		return nil
	}
	sm := decodeObject(streakRes.Data)
	if makeupCardBalance(sm) <= 0 {
		return nil
	}
	if streakObj := decodeObject(sm["streak"]); streakObj != nil {
		var madeUp []string
		if json.Unmarshal(streakObj["makeup_dates"], &madeUp) == nil {
			for _, date := range madeUp {
				if len(date) >= 10 && date[:10] == yesterday {
					return nil
				}
			}
		}
	}
	if _, err := s.growthCall(ctx, http.MethodPost, wbMakeupUsePath, map[string]any{"target_date": yesterday}); err != nil {
		if isAuthFatal(err) {
			return err
		}
		if isBenignBusinessErr(err, "no makeup needed", "already", "已补") {
			return nil
		}
		return err
	}
	d.Makeup = yesterday
	d.Actions = append(d.Actions, "使用补签卡补签 "+yesterday)
	return nil
}

type redeemTier struct {
	Tier  string
	Days  int64
	State string
}

func (s *wbAutomationSession) stepRedeem(ctx context.Context, d *wbGrowthDetails) error {
	res, err := s.growthCall(ctx, http.MethodGet, wbStreakPath, nil)
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		return nil
	}
	data := decodeObject(res.Data)
	redemption := decodeObject(data["redemption_status"])
	statuses := map[string]string{
		"7d":  strings.ToLower(firstJSONString(redemption, "tier_7d_status")),
		"14d": strings.ToLower(firstJSONString(redemption, "tier_14d_status")),
		"28d": strings.ToLower(firstJSONString(redemption, "tier_28d_status")),
	}
	defaults := []redeemTier{{Tier: "7d", Days: 7}, {Tier: "14d", Days: 14}, {Tier: "28d", Days: 28}}
	var tiers []redeemTier
	var rows []json.RawMessage
	if json.Unmarshal(redemption["tiers"], &rows) == nil && len(rows) > 0 {
		for _, row := range rows {
			rm := decodeObject(row)
			tier := firstJSONString(rm, "tier")
			if tier == "" {
				continue
			}
			days, _ := mapInt64(rm, "days")
			state := statuses[tier]
			if state == "" {
				state = strings.ToLower(firstJSONString(rm, "status"))
			}
			tiers = append(tiers, redeemTier{Tier: tier, Days: days, State: state})
		}
	}
	if len(tiers) == 0 {
		for _, t := range defaults {
			t.State = statuses[t.Tier]
			tiers = append(tiers, t)
		}
	}
	allUnknown := true
	for _, t := range tiers {
		if t.State != "" {
			allUnknown = false
			break
		}
	}
	if allUnknown {
		if sumRes, sumErr := s.growthCall(ctx, http.MethodGet, wbRedeemSummaryPath, nil); sumErr == nil {
			sm := decodeObject(sumRes.Data)
			fallback := map[string]string{
				"7d":  strings.ToLower(firstJSONString(sm, "starter_status")),
				"14d": strings.ToLower(firstJSONString(sm, "advanced_status")),
				"28d": strings.ToLower(firstJSONString(sm, "legendary_status")),
			}
			for i := range tiers {
				if tiers[i].State == "" {
					tiers[i].State = fallback[tiers[i].Tier]
				}
			}
		}
	}
	for _, tier := range tiers {
		if tier.State == "" || tier.State == "claimed" || tier.State == "locked" {
			continue
		}
		body := map[string]any{"tier": tier.Tier, "client_token": clientToken()}
		redeemRes, redeemErr := s.growthCall(ctx, http.MethodPost, wbRedeemPath, body)
		if redeemErr != nil && tier.Days > 0 && isBenignBusinessErr(redeemErr, "unknown tier") {
			body = map[string]any{"tier": tier.Days, "client_token": clientToken()}
			redeemRes, redeemErr = s.growthCall(ctx, http.MethodPost, wbRedeemPath, body)
		}
		if redeemErr != nil {
			if isAuthFatal(redeemErr) {
				return redeemErr
			}
			if isBenignBusinessErr(redeemErr, "连登", "天数不足", "not enough", "insufficient", "locked", "已兑换", "already") {
				continue
			}
			if statusOf(redeemErr) >= 400 && statusOf(redeemErr) < 500 {
				d.warnf("连登兑换 %s 被拒绝: %v", tier.Tier, redeemErr)
				continue
			}
			return redeemErr
		}
		rm := decodeObject(redeemRes.Data)
		credit, _ := mapInt64(rm, "credit_granted", "credit")
		energy, _ := mapInt64(rm, "energy_granted", "energy")
		d.CreditsGained += credit
		d.EnergyGained += energy
		d.Redeemed = append(d.Redeemed, tier.Tier)
		msg := "兑换连登档位 " + tier.Tier
		if credit > 0 || energy > 0 {
			msg += fmt.Sprintf("（+%d 积分 +%d 能量）", credit, energy)
		}
		d.Actions = append(d.Actions, msg)
	}
	return nil
}

func (s *wbAutomationSession) stepLottery(ctx context.Context, d *wbGrowthDetails) error {
	chances, err := s.lotteryChances(ctx)
	if err != nil {
		if isAuthFatal(err) {
			return err
		}
		return nil
	}
	if chances <= 0 {
		return nil
	}
	if chances > 20 {
		chances = 20
	}
	for i := int64(0); i < chances; i++ {
		drawRes, drawErr := s.growthCall(ctx, http.MethodPost, wbLotteryDrawPath, map[string]any{"client_token": clientToken()})
		if drawErr != nil {
			if isAuthFatal(drawErr) {
				return drawErr
			}
			if isBenignBusinessErr(drawErr, "chance", "次数", "insufficient", "balance") {
				break
			}
			return drawErr
		}
		dm := decodeObject(drawRes.Data)
		prize := firstJSONString(dm, "prize_name", "name", "prize", "title")
		if prize == "" {
			prize = "未知奖品"
		}
		if credit, ok := mapInt64(dm, "credit", "credit_granted"); ok && credit > 0 {
			d.CreditsGained += credit
		}
		d.LotteryDraws++
		d.Actions = append(d.Actions, "抽奖获得 "+prize)
	}
	return nil
}

func (s *wbAutomationSession) lotteryChances(ctx context.Context) (int64, error) {
	res, err := s.growthCall(ctx, http.MethodGet, wbLotteryChancesPath, nil)
	if err == nil {
		m := decodeObject(res.Data)
		if n, ok := mapInt64(m, "balance", "chances", "remaining", "count"); ok {
			return n, nil
		}
		return 0, nil
	}
	if isAuthFatal(err) {
		return 0, err
	}
	sumRes, sumErr := s.growthCall(ctx, http.MethodGet, wbLotterySummaryPath, nil)
	if sumErr != nil {
		return 0, sumErr
	}
	m := decodeObject(sumRes.Data)
	n, _ := mapInt64(m, "chances", "balance", "remaining", "count")
	return n, nil
}
