//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type seedanceTaskRepo struct {
	tasks map[string]*service.GrokMediaTask
}

func (r *seedanceTaskRepo) Create(_ context.Context, task *service.GrokMediaTask) error {
	if r.tasks == nil {
		r.tasks = make(map[string]*service.GrokMediaTask)
	}
	cp := *task
	cp.ID = int64(len(r.tasks) + 1)
	r.tasks[cp.UpstreamRequestID] = &cp
	task.ID = cp.ID
	return nil
}

func (r *seedanceTaskRepo) GetByRequestID(_ context.Context, userID int64, memberID *int64, upstreamRequestID string) (*service.GrokMediaTask, error) {
	task := r.tasks[upstreamRequestID]
	if task == nil || task.UserID != userID || !seedanceTestMemberIDEqual(task.MemberID, memberID) {
		return nil, service.ErrGrokMediaTaskNotFound
	}
	cp := *task
	return &cp, nil
}

func seedanceTestMemberIDEqual(left, right *int64) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func TestSeedanceHandlerLifecycleAndOwnership(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI)
	var owner int64
	upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		body := `{"id":"task-ark","status":"queued"}`
		if req.Method == http.MethodPost {
			owner = id
		} else {
			require.Equal(t, owner, id)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	newContext := func(method string) (*gin.Context, *httptest.ResponseRecorder) {
		c, w := grokMediaSlotContext(context.Background(), method == http.MethodPost)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.Group.Platform = service.PlatformOpenAI
		body := ""
		if method == http.MethodPost {
			body = `{"model":"doubao-seedance","content":[{"type":"text","text":"waves"}]}`
		}
		c.Request = httptest.NewRequest(method, "/api/v3/contents/generations/tasks", strings.NewReader(body))
		c.Params = gin.Params{{Key: "task_id", Value: "task-ark"}}
		return c, w
	}
	c, w := newContext(http.MethodPost)
	h.SeedanceTasks(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Positive(t, owner)
	require.Len(t, bindings.pending, 1)
	slots.assertReleased(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		c, w = newContext(method)
		h.SeedanceTasks(c)
		require.Equal(t, 200, w.Code, w.Body.String())
		slots.assertReleased(t)
	}
	for _, other := range []string{"user", "key", "group", "task", "provider"} {
		c, w = newContext(http.MethodGet)
		key, _ := middleware.GetAPIKeyFromContext(c)
		switch other {
		case "user":
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11, Concurrency: 5})
		case "key":
			key.ID = 21
		case "group":
			group := int64(25)
			key.GroupID = &group
		case "task":
			c.Params = gin.Params{{Key: "task_id", Value: "other"}}
		case "provider":
			c.Params = gin.Params{{Key: "request_id", Value: "task-ark"}}
		}
		before := upstream.calls
		if other == "provider" {
			h.GrokVideoStatus(c)
		} else {
			h.SeedanceTasks(c)
		}
		require.Equal(t, 404, w.Code, other+": "+w.Body.String())
		require.Equal(t, before, upstream.calls)
		slots.assertReleased(t)
	}
	c, _ = newContext(http.MethodGet)
	key, _ := middleware.GetAPIKeyFromContext(c)
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	result := &service.OpenAIForwardResult{Usage: service.OpenAIUsage{OutputTokens: 12345}, ResponseID: "seedance:task-ark"}
	for i := range 20 {
		billed := prepareSeedanceCompletionBilling(context.Background(), h, key, subject, result.ResponseID, result)
		if i == 0 {
			require.NotNil(t, billed)
			require.Equal(t, "doubao-seedance", billed.BillingModel)
			require.Equal(t, 12345, billed.Usage.OutputTokens)
			require.Zero(t, billed.VideoCount)
		} else {
			require.Nil(t, billed)
		}
	}
	require.Len(t, bindings.billed, 1)
}

func TestSeedanceHandlerUsesPersistedMemberTaskAccount(t *testing.T) {
	h, slots, _, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI)
	repo := &seedanceTaskRepo{tasks: map[string]*service.GrokMediaTask{}}
	h.grokMediaTaskRepository = repo
	memberID := int64(88)
	postAccountID := int64(0)
	upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
		switch req.Method {
		case http.MethodPost:
			postAccountID = id
		case http.MethodGet, http.MethodDelete:
			require.Equal(t, postAccountID, id)
		default:
			t.Fatalf("unexpected upstream method %s", req.Method)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"task-ark","status":"queued"}`))}, nil
	}

	c, w := seedanceMemberContext(t, http.MethodPost, "", memberID, 20, 24)
	h.SeedanceTasks(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Positive(t, postAccountID)
	taskKey := service.SeedanceTaskKey("task-ark")
	createdTask := repo.tasks[taskKey]
	require.NotNil(t, createdTask)
	require.Equal(t, taskKey, createdTask.UpstreamRequestID)
	require.Equal(t, int64(10), createdTask.UserID)
	require.Equal(t, int64(20), createdTask.APIKeyID)
	require.NotNil(t, createdTask.MemberID)
	require.Equal(t, memberID, *createdTask.MemberID)
	require.Equal(t, int64(24), createdTask.GroupID)
	require.Equal(t, postAccountID, createdTask.AccountID)
	slots.assertReleased(t)

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		c, w = seedanceMemberContext(t, method, "task-ark", memberID, 20, 24)
		h.SeedanceTasks(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		slots.assertReleased(t)
	}

	for _, tc := range []struct {
		name     string
		userID   int64
		memberID int64
		keyID    int64
		groupID  int64
		taskID   string
	}{
		{name: "user", userID: 11, memberID: 88, keyID: 20, groupID: 24, taskID: "task-ark"},
		{name: "member", userID: 10, memberID: 89, keyID: 20, groupID: 24, taskID: "task-ark"},
		{name: "key", userID: 10, memberID: 88, keyID: 21, groupID: 24, taskID: "task-ark"},
		{name: "group", userID: 10, memberID: 88, keyID: 20, groupID: 25, taskID: "task-ark"},
		{name: "task", userID: 10, memberID: 88, keyID: 20, groupID: 24, taskID: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := upstream.calls
			c, w := seedanceMemberContext(t, http.MethodGet, tc.taskID, tc.memberID, tc.keyID, tc.groupID)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.userID, Concurrency: 5})
			h.SeedanceTasks(c)
			require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			require.Equal(t, before, upstream.calls)
			slots.assertReleased(t)
		})
	}
}

func seedanceMemberContext(t *testing.T, method, taskID string, memberID, keyID, groupID int64) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, w := grokMediaSlotContext(context.Background(), false)
	body := ""
	if method == http.MethodPost {
		body = `{"model":"doubao-seedance","content":[{"type":"text","text":"waves"}]}`
	}
	path := "/api/v3/contents/generations/tasks"
	if method != http.MethodPost {
		path += "/" + strings.TrimSpace(taskID)
	}
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "task_id", Value: taskID}}
	key, ok := middleware.GetAPIKeyFromContext(c)
	require.True(t, ok)
	key.ID = keyID
	key.MemberID = &memberID
	key.Member = &service.EnterpriseMember{
		ID: memberID, EnterpriseUserID: key.UserID, Version: 1, Status: service.EnterpriseMemberStatusActive,
		Groups: []service.Group{{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true, AllowImageGeneration: true}},
	}
	key.GroupID = nil
	key.Group = nil
	key.User = &service.User{ID: key.UserID, Role: service.RoleUser, AccountType: service.UserAccountTypeEnterprise, Status: service.StatusActive, Balance: 1}
	c.Set(string(middleware.ContextKeyAPIKey), key)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	middleware.ResolveEnterpriseMemberGroup(nil, nil, nil, cfg, func(c *gin.Context, status int, message string) {
		c.JSON(status, gin.H{"error": gin.H{"message": message}})
	})(c)
	require.False(t, c.IsAborted(), w.Body.String())
	return c, w
}
