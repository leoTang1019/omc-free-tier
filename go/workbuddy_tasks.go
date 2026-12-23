package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/leoTang1019/omc-free-tier/automation"
)

var safeTaskCode = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,96}$`)

type wbTaskInfo struct {
	Code         string
	Title        string
	RewardCredit int64
	RewardEnergy int64
	Locked       bool
	ClaimedFlag  bool
	AcceptStatus string
	Status       string
	Current      int64
	Target       int64
	ValidEnd     string
	Sources      map[string]bool
}

func (t wbTaskInfo) claimed() bool {
	return t.ClaimedFlag || t.AcceptStatus == "claimed" || t.Status == "claimed"
}

func (t wbTaskInfo) done() bool {
	if t.claimed() {
		return true
	}
	switch t.AcceptStatus {
	case "completed", "complete":
		return true
	}
	switch t.Status {
	case "completed", "complete", "done", "claimable":
		return true
	}
	return t.Target > 0 && t.Current >= t.Target
}

func parseWBRepoTask(m map[string]json.RawMessage) (wbTaskInfo, bool) {
	var t wbTaskInfo
	t.Code = firstJSONString(m, "task_code", "code")
	if !safeTaskCode.MatchString(t.Code) {
		return t, false
	}
	t.Title = firstJSONString(m, "title", "name")
	if t.Title == "" {
		t.Title = t.Code
	}
	t.RewardCredit, _ = mapInt64(m, "reward_credit", "credit")
	t.RewardEnergy, _ = mapInt64(m, "reward_energy", "energy")
	t.Locked, _ = mapBool(m, "locked")
	t.ClaimedFlag, _ = mapBool(m, "claimed")
	t.AcceptStatus = strings.ToLower(firstJSONString(m, "accept_status"))
	t.Status = strings.ToLower(firstJSONString(m, "status", "task_status"))
	t.ValidEnd = firstJSONString(m, "valid_end")
	t.Current, _ = mapInt64(m, "current")
	t.Target, _ = mapInt64(m, "target")
	if progress, ok := m["progress"]; ok && len(progress) > 0 && string(progress) != "null" {
		pm := decodeObject(progress)
		if cur, ok := mapInt64(pm, "current"); ok {
			t.Current = cur
		}
		if target, ok := mapInt64(pm, "target"); ok {
			t.Target = target
		}
	}
	t.Sources = map[string]bool{}
	return t, true
}

func parseTaskList(res wbCallResult) []wbTaskInfo {
	data := decodeObject(res.Data)
	rawList, ok := data["tasks"]
	if !ok {
		if raw, okTop := res.Top["tasks"]; okTop {
			rawList = raw
		} else {
			var direct []json.RawMessage
			if json.Unmarshal(res.Data, &direct) == nil {
				rawList, _ = json.Marshal(direct)
			}
		}
	}
	var items []json.RawMessage
	_ = json.Unmarshal(rawList, &items)
	out := make([]wbTaskInfo, 0, len(items))
	for _, raw := range items {
		if t, ok := parseWBRepoTask(decodeObject(raw)); ok {
			out = append(out, t)
		}
	}
	return out
}

func mergeTaskInfo(dst *wbTaskInfo, src wbTaskInfo, source string) {
	dst.Sources[source] = true
	if (dst.Title == "" || dst.Title == dst.Code) && src.Title != "" {
		dst.Title = src.Title
	}
	if src.RewardCredit > dst.RewardCredit {
		dst.RewardCredit = src.RewardCredit
	}
	if src.RewardEnergy > dst.RewardEnergy {
		dst.RewardEnergy = src.RewardEnergy
	}
	if src.Target > 0 && (dst.Target == 0 || src.Current > dst.Current) {
		dst.Target = src.Target
		dst.Current = src.Current
	}
	if dst.AcceptStatus == "" && src.AcceptStatus != "" {
		dst.AcceptStatus = src.AcceptStatus
	}
	if dst.Status == "" && src.Status != "" {
		dst.Status = src.Status
	}
	dst.ClaimedFlag = dst.ClaimedFlag || src.ClaimedFlag
	dst.Locked = dst.Locked && src.Locked
	if dst.ValidEnd == "" {
		dst.ValidEnd = src.ValidEnd
	}
}

type wbTaskPending struct {
	TaskCode     string `json:"task_code"`
	Title        string `json:"title"`
	Current      int64  `json:"current"`
	Target       int64  `json:"target"`
	RewardCredit int64  `json:"reward_credit,omitempty"`
	RewardEnergy int64  `json:"reward_energy,omitempty"`
	ValidEnd     string `json:"valid_end,omitempty"`
}

type wbTasksDetails struct {
	Accepted       int             `json:"accepted"`
	RetryAccepted  int             `json:"retry_accepted,omitempty"`
	Claimed        int             `json:"claimed"`
	AlreadyClaimed int             `json:"already_claimed,omitempty"`
	Completed      []string        `json:"completed,omitempty"`
	CreditsGained  int64           `json:"credits_gained,omitempty"`
	EnergyGained   int64           `json:"energy_gained,omitempty"`
	Pending        []wbTaskPending `json:"pending,omitempty"`
	Failures       []string        `json:"failures,omitempty"`
	Warnings       []string        `json:"warnings,omitempty"`
}

// wbTaskCompletion lets an integration implement the real action for a task
// code that cannot be completed by accepting or claiming alone (for example a
// vendor-specific usage task). Hooks are optional: without one the engine
// still accepts tasks and claims every reward the account has already earned.
type wbTaskCompletion func(ctx context.Context, sess *wbAutomationSession, task wbTaskInfo) (string, error)

var (
	wbTaskCompletionMu sync.RWMutex
	wbTaskCompletions  = map[string]wbTaskCompletion{}
)

func registerWBTaskCompletion(code string, fn wbTaskCompletion) {
	wbTaskCompletionMu.Lock()
	defer wbTaskCompletionMu.Unlock()
	if fn == nil {
		delete(wbTaskCompletions, code)
		return
	}
	wbTaskCompletions[code] = fn
}

func wbTaskCompletionFor(code string) wbTaskCompletion {
	wbTaskCompletionMu.RLock()
	defer wbTaskCompletionMu.RUnlock()
	return wbTaskCompletions[code]
}

func mergeTaskLists(desktopTasks, mpTasks, levelTasks []wbTaskInfo) map[string]*wbTaskInfo {
	merged := map[string]*wbTaskInfo{}
	add := func(tasks []wbTaskInfo, source string) {
		for _, t := range tasks {
			if existing, ok := merged[t.Code]; ok {
				mergeTaskInfo(existing, t, source)
				continue
			}
			copyTask := t
			copyTask.Sources = map[string]bool{source: true}
			merged[t.Code] = &copyTask
		}
	}
	add(desktopTasks, "desktop")
	add(mpTasks, "mp")
	add(levelTasks, "level")
	return merged
}

func sortedTaskCodes(merged map[string]*wbTaskInfo) []string {
	codes := make([]string, 0, len(merged))
	for code := range merged {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
}

func chunkStrings(values []string, size int) [][]string {
	if size <= 0 {
		size = 20
	}
	var out [][]string
	for i := 0; i < len(values); i += size {
		end := i + size
		if end > len(values) {
			end = len(values)
		}
		out = append(out, values[i:end])
	}
	return out
}

func (s *wbAutomationSession) acceptTasks(ctx context.Context, channel string, tasks []wbTaskInfo, headersFn func() http.Header, attempted map[string]bool, details *wbTasksDetails, reload func(context.Context) []wbTaskInfo) {
	pending := make([]string, 0, len(tasks))
	for _, t := range tasks {
		if t.Locked || t.claimed() || t.AcceptStatus != "not_accepted" || attempted[t.Code] {
			continue
		}
		attempted[t.Code] = true
		pending = append(pending, t.Code)
	}
	acceptBatch := func(batch []string) (map[string]string, error) {
		failed := map[string]string{}
		res, err := s.callPaths(ctx, http.MethodPost, wbChatBase(s.spec), s.growthPaths(wbGrowthAcceptPath), headersFn, map[string]any{"task_codes": batch})
		if err != nil {
			return nil, err
		}
		for _, container := range []map[string]json.RawMessage{decodeObject(res.Data), res.Top} {
			resultsRaw, ok := container["results"]
			if !ok {
				continue
			}
			var rows []json.RawMessage
			if json.Unmarshal(resultsRaw, &rows) == nil {
				for _, row := range rows {
					rm := decodeObject(row)
					code := firstJSONString(rm, "task_code", "code")
					status := strings.ToLower(firstJSONString(rm, "status"))
					if code != "" && status == "error" {
						failed[code] = firstJSONString(rm, "message", "msg")
					}
				}
			}
			break
		}
		return failed, nil
	}

	var okCodes []string
	for _, batch := range chunkStrings(pending, 20) {
		failed, err := acceptBatch(batch)
		if err != nil {
			if channel == "mp" && (statusOf(err) == http.StatusForbidden || statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusBadRequest) {
				details.Warnings = append(details.Warnings, "小程序任务接单通道不可用，已跳过")
				continue
			}
			details.Failures = append(details.Failures, fmt.Sprintf("接单失败（%s）: %v", channel, err))
			continue
		}
		for _, code := range batch {
			if msg, bad := failed[code]; bad {
				details.Failures = append(details.Failures, fmt.Sprintf("接单失败 %s: %s", code, msg))
				continue
			}
			okCodes = append(okCodes, code)
		}
	}
	if len(okCodes) == 0 {
		return
	}
	// Upstream can answer 200 without registering acceptance. Re-read once and
	// re-accept only codes explicitly still reported as not_accepted.
	if reload != nil {
		if fresh := reload(ctx); len(fresh) > 0 {
			byCode := make(map[string]wbTaskInfo, len(fresh))
			for _, t := range fresh {
				byCode[t.Code] = t
			}
			var retryCodes []string
			for _, code := range okCodes {
				if f, ok := byCode[code]; ok && strings.ToLower(strings.TrimSpace(f.AcceptStatus)) == "not_accepted" {
					retryCodes = append(retryCodes, code)
				}
			}
			for _, batch := range chunkStrings(retryCodes, 20) {
				if _, err := acceptBatch(batch); err != nil {
					details.Warnings = append(details.Warnings, fmt.Sprintf("接单回读后补登请求失败: %v", err))
					continue
				}
				details.RetryAccepted += len(batch)
			}
		}
	}
	okSet := make(map[string]bool, len(okCodes))
	for _, code := range okCodes {
		okSet[code] = true
	}
	for i := range tasks {
		if okSet[tasks[i].Code] {
			tasks[i].AcceptStatus = "accepted"
		}
	}
	details.Accepted += len(okCodes)
}

type wbClaimReward struct {
	AlreadyClaimed bool
	Credit         int64
	Energy         int64
}

func parseClaimReward(res wbCallResult) wbClaimReward {
	var out wbClaimReward
	for _, m := range []map[string]json.RawMessage{decodeObject(res.Data), res.Top} {
		if v, ok := mapBool(m, "already_claimed", "alreadyClaimed"); ok {
			out.AlreadyClaimed = out.AlreadyClaimed || v
		}
		if v, ok := mapInt64(m, "credit", "reward_credit", "credit_granted"); ok && v > 0 {
			out.Credit = v
		}
		if v, ok := mapInt64(m, "energy", "reward_energy"); ok && v > 0 {
			out.Energy = v
		}
	}
	return out
}

func (s *wbAutomationSession) claimTask(ctx context.Context, t wbTaskInfo, details *wbTasksDetails) {
	escaped := url.PathEscape(t.Code)
	var res wbCallResult
	var err error
	if t.Sources["mp"] && !t.Sources["desktop"] {
		// Mini-program-only tasks expect the mp header on the chat domain. A
		// 400 there means this task/tenant only served the web claim form.
		res, err = s.call(ctx, http.MethodPost, wbChatBase(s.spec)+wbTaskClaimV2Prefix+escaped+wbTaskClaimSuffix, s.mpHeaders, nil)
		if err != nil && (statusOf(err) == http.StatusBadRequest || statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusMethodNotAllowed) {
			res, err = s.call(ctx, http.MethodPost, wbWebBase(s.spec)+wbTaskClaimV1Prefix+escaped+wbTaskClaimSuffix, s.webHeaders, nil)
		}
	} else {
		// Web growth center is the documented claim endpoint. Fall back to the
		// CLI-domain v2 path only when the web route says 404/405.
		res, err = s.call(ctx, http.MethodPost, wbWebBase(s.spec)+wbTaskClaimV1Prefix+escaped+wbTaskClaimSuffix, s.webHeaders, nil)
		if err != nil && (statusOf(err) == http.StatusNotFound || statusOf(err) == http.StatusMethodNotAllowed) {
			res, err = s.call(ctx, http.MethodPost, wbChatBase(s.spec)+wbTaskClaimV2Prefix+escaped+wbTaskClaimSuffix, s.authHeaders, nil)
		}
	}
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "already") || strings.Contains(msg, "已领") {
			details.AlreadyClaimed++
			return
		}
		details.Failures = append(details.Failures, fmt.Sprintf("领取 %s 失败: %v", t.Code, err))
		return
	}
	reward := parseClaimReward(res)
	if reward.AlreadyClaimed {
		details.AlreadyClaimed++
		return
	}
	details.Claimed++
	details.CreditsGained += reward.Credit
	details.EnergyGained += reward.Energy
}

func (s *wbAutomationSession) runTasks(ctx context.Context) (automation.Result, error) {
	details := &wbTasksDetails{}
	desktopTasks := []wbTaskInfo{}
	mpTasks := []wbTaskInfo{}
	levelTasks := []wbTaskInfo{}

	res, err := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV2Path, s.authHeaders, nil)
	if err != nil {
		if statusOf(err) == http.StatusNotFound {
			res, err = s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV1Path, s.authHeaders, nil)
		}
		if err != nil {
			if statusOf(err) == http.StatusForbidden || isEnterpriseUnsupported(err) {
				return automation.Result{Status: automation.StatusSkipped, Summary: "当前账号不支持成长任务体系"}, nil
			}
			return automation.Result{}, fmt.Errorf("查询任务列表失败: %v", err)
		}
	}
	desktopTasks = parseTaskList(res)

	if mpRes, mpErr := s.mpGrowthCall(ctx, http.MethodGet, wbGrowthTasksV2Path, nil); mpErr == nil {
		mpTasks = parseTaskList(mpRes)
	} else if statusOf(mpErr) == http.StatusUnauthorized {
		return automation.Result{}, fmt.Errorf("查询小程序任务失败: %v", mpErr)
	} else {
		details.Warnings = append(details.Warnings, "小程序任务列表不可用，已仅处理桌面端任务")
	}

	if levelRes, levelErr := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV1Path, s.authHeaders, nil); levelErr == nil {
		levelTasks = parseTaskList(levelRes)
	} else if statusOf(levelErr) == http.StatusUnauthorized {
		return automation.Result{}, fmt.Errorf("查询等级任务失败: %v", levelErr)
	}

	attempted := map[string]bool{}
	reloadDesktop := func(ctx context.Context) []wbTaskInfo {
		res, err := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV2Path, s.authHeaders, nil)
		if err != nil && statusOf(err) == http.StatusNotFound {
			res, err = s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV1Path, s.authHeaders, nil)
		}
		if err != nil {
			return nil
		}
		return parseTaskList(res)
	}
	reloadMP := func(ctx context.Context) []wbTaskInfo {
		res, err := s.mpGrowthCall(ctx, http.MethodGet, wbGrowthTasksV2Path, nil)
		if err != nil {
			return nil
		}
		return parseTaskList(res)
	}
	s.acceptTasks(ctx, "desktop", desktopTasks, s.authHeaders, attempted, details, reloadDesktop)
	s.acceptTasks(ctx, "mp", mpTasks, s.mpHeaders, attempted, details, reloadMP)

	merged := mergeTaskLists(desktopTasks, mpTasks, levelTasks)

	actionsRun := 0
	for _, code := range sortedTaskCodes(merged) {
		t := *merged[code]
		if t.Locked || t.claimed() || t.done() {
			continue
		}
		action := wbTaskCompletionFor(code)
		if action == nil {
			continue
		}
		desc, actionErr := action(ctx, s, t)
		if actionErr != nil {
			details.Warnings = append(details.Warnings, fmt.Sprintf("完成任务 %s 失败: %v", code, actionErr))
			continue
		}
		actionsRun++
		if desc != "" {
			details.Completed = append(details.Completed, desc)
		}
	}
	if actionsRun > 0 {
		refreshed := false
		if fresh, freshErr := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV2Path, s.authHeaders, nil); freshErr == nil {
			desktopTasks = parseTaskList(fresh)
			refreshed = true
		} else if fresh, freshErr := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV1Path, s.authHeaders, nil); freshErr == nil {
			desktopTasks = parseTaskList(fresh)
			refreshed = true
		}
		if fresh, freshErr := s.mpGrowthCall(ctx, http.MethodGet, wbGrowthTasksV2Path, nil); freshErr == nil {
			mpTasks = parseTaskList(fresh)
		}
		if fresh, freshErr := s.call(ctx, http.MethodGet, wbChatBase(s.spec)+wbGrowthTasksV1Path, s.authHeaders, nil); freshErr == nil {
			levelTasks = parseTaskList(fresh)
		}
		if refreshed {
			merged = mergeTaskLists(desktopTasks, mpTasks, levelTasks)
		} else {
			details.Warnings = append(details.Warnings, "任务完成后回读列表失败，保留本轮动作结果")
		}
	}

	claimsThisRun := 0
	for _, code := range sortedTaskCodes(merged) {
		t := *merged[code]
		if t.Locked || t.claimed() {
			continue
		}
		if !t.done() || claimsThisRun >= wbMaxAutoClaimActions {
			details.Pending = append(details.Pending, wbTaskPending{
				TaskCode:     t.Code,
				Title:        t.Title,
				Current:      t.Current,
				Target:       t.Target,
				RewardCredit: t.RewardCredit,
				RewardEnergy: t.RewardEnergy,
				ValidEnd:     t.ValidEnd,
			})
			continue
		}
		claimsThisRun++
		s.claimTask(ctx, t, details)
	}

	status := automation.StatusOK
	if len(details.Failures) > 0 {
		status = automation.StatusPartial
	}
	parts := make([]string, 0, 5)
	if len(details.Completed) > 0 {
		parts = append(parts, fmt.Sprintf("执行 %d 项任务动作", len(details.Completed)))
	}
	if details.Accepted > 0 {
		parts = append(parts, fmt.Sprintf("接单 %d 个任务", details.Accepted))
	}
	if details.Claimed > 0 {
		reward := fmt.Sprintf("领取 %d 项奖励", details.Claimed)
		if details.CreditsGained > 0 || details.EnergyGained > 0 {
			reward += fmt.Sprintf("（+%d 积分 +%d 能量）", details.CreditsGained, details.EnergyGained)
		}
		parts = append(parts, reward)
	}
	if details.AlreadyClaimed > 0 {
		parts = append(parts, fmt.Sprintf("%d 项已领过", details.AlreadyClaimed))
	}
	if len(details.Pending) > 0 {
		parts = append(parts, fmt.Sprintf("%d 项任务待完成/待领奖", len(details.Pending)))
	}
	if len(parts) == 0 && len(details.Failures) == 0 {
		parts = append(parts, "暂无可接/可领任务")
	}
	if len(details.Failures) > 0 {
		parts = append(parts, fmt.Sprintf("%d 项失败", len(details.Failures)))
	}
	return automation.Result{
		Status:  status,
		Summary: strings.Join(parts, "，"),
		Credits: float64(details.CreditsGained),
		Details: details,
	}, nil
}
