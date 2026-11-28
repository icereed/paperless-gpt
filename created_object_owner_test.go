package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// paperless-ngx makes the request user the owner of a new object unless the
// body has an "owner" key, so the key itself is what matters, not its value.
func TestCreatedObjectOwner(t *testing.T) {
	tests := []struct {
		mode      string
		wantOwner bool // body must carry "owner": null
	}{
		{mode: "", wantOwner: false},
		{mode: CreatedObjectOwnerAPIUser, wantOwner: false},
		{mode: CreatedObjectOwnerNone, wantOwner: true},
	}

	for _, tt := range tests {
		t.Run("mode="+tt.mode, func(t *testing.T) {
			env := newTestEnv(t)
			defer env.teardown()
			env.client.CreatedObjectOwner = tt.mode

			posted := map[string]map[string]json.RawMessage{}
			capture := func(path, listBody string) {
				env.setMockResponse(path, func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						w.WriteHeader(http.StatusOK)
						w.Write([]byte(listBody))
						return
					}
					body, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					var fields map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(body, &fields))
					posted[path] = fields
					w.WriteHeader(http.StatusCreated)
					w.Write([]byte(`{"id": 42}`))
				})
			}
			capture("/api/tags/", `{"results": []}`)
			capture("/api/correspondents/", `{"results": []}`)

			ctx := context.Background()
			id, err := env.client.CreateTag(ctx, "new-tag")
			require.NoError(t, err)
			assert.Equal(t, 42, id)
			id, err = env.client.CreateOrGetCorrespondent(ctx, instantiateCorrespondent("New Corp"))
			require.NoError(t, err)
			assert.Equal(t, 42, id)

			for path, fields := range posted {
				owner, ok := fields["owner"]
				assert.Equal(t, tt.wantOwner, ok, "%s: owner key present", path)
				if ok {
					assert.JSONEq(t, "null", string(owner), path)
				}
			}
			assert.JSONEq(t, `"new-tag"`, string(posted["/api/tags/"]["name"]))
			assert.JSONEq(t, `"New Corp"`, string(posted["/api/correspondents/"]["name"]))
			assert.Contains(t, posted["/api/correspondents/"], "set_permissions")
		})
	}
}

func TestCreateObjectBodyKeepsExplicitOwner(t *testing.T) {
	client := NewPaperlessClient("http://example.com", "test-token")
	client.CreatedObjectOwner = CreatedObjectOwnerNone

	owner := 7
	corr := instantiateCorrespondent("Owned Corp")
	corr.Owner = &owner
	body, err := client.createObjectBody(context.Background(), corr)
	require.NoError(t, err)

	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	assert.JSONEq(t, "7", string(fields["owner"]))
}

// emptyCorrespondentPermissions is how a correspondent's set_permissions
// marshals when nobody set any.
const emptyCorrespondentPermissions = `{"view": {"users": null, "groups": null}, "change": {"users": null, "groups": null}}`

// mockUISettings serves GET /api/ui_settings/ and counts the requests.
func mockUISettings(t *testing.T, env *testEnv, status int, body string) *int {
	requests := 0
	env.setMockResponse("/api/ui_settings/", func(w http.ResponseWriter, r *http.Request) {
		requests++
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
	return &requests
}

// captureCreates answers GETs with an empty list and records the body of
// every POST, keyed by path.
func captureCreates(t *testing.T, env *testEnv, paths ...string) map[string]map[string]json.RawMessage {
	posted := map[string]map[string]json.RawMessage{}
	for _, path := range paths {
		env.setMockResponse(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(`{"results": []}`))
				return
			}
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &fields))
			posted[path] = fields
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id": 42}`))
		})
	}
	return posted
}

// paperless_defaults sends what the API user set under Settings > Permissions
// in the web UI, read from GET /api/ui_settings/ the way the web UI reads it.
// Whenever that fails, the object is created as with api_user.
func TestCreatedObjectOwnerPaperlessDefaults(t *testing.T) {
	tests := []struct {
		name       string
		uiStatus   int
		uiSettings string
		wantOwner  string // JSON value of "owner"; empty: key left out
		wantPerms  string // JSON value of set_permissions; empty: none added
	}{
		{
			name:       "owner and groups",
			uiStatus:   http.StatusOK,
			uiSettings: `{"user": {"id": 3}, "settings": {"language": "de-de", "permissions": {"default_owner": 3, "default_view_users": [], "default_view_groups": [2], "default_edit_users": [5], "default_edit_groups": []}}}`,
			wantOwner:  "3",
			wantPerms:  `{"view": {"users": [], "groups": [2]}, "change": {"users": [5], "groups": []}}`,
		},
		{
			name:       "no owner",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_owner": null, "default_view_users": [], "default_view_groups": [], "default_edit_users": [], "default_edit_groups": []}}}`,
			wantOwner:  "null",
		},
		{
			// The web UI uses the current user when no default owner was chosen.
			name:       "owner never chosen",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_view_groups": [2]}}}`,
			wantPerms:  `{"view": {"users": [], "groups": [2]}, "change": {"users": [], "groups": []}}`,
		},
		{
			name:       "owner stored as string",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_owner": "4"}}}`,
			wantOwner:  "4",
		},
		{
			name:       "no defaults set yet",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"language": "en-us"}}`,
		},
		{
			name:       "no view permission on UI settings",
			uiStatus:   http.StatusForbidden,
			uiSettings: `{"detail": "You do not have permission to perform this action."}`,
		},
		{
			name:       "server error",
			uiStatus:   http.StatusInternalServerError,
			uiSettings: `{"detail": "boom"}`,
		},
		{
			name:       "owner is not a user id",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_owner": "admin", "default_view_groups": [2]}}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			defer env.teardown()
			env.client.CreatedObjectOwner = CreatedObjectOwnerPaperlessDefaults
			uiRequests := mockUISettings(t, env, tt.uiStatus, tt.uiSettings)
			posted := captureCreates(t, env, "/api/tags/", "/api/correspondents/")

			ctx := context.Background()
			id, err := env.client.CreateTag(ctx, "new-tag")
			require.NoError(t, err)
			assert.Equal(t, 42, id)
			id, err = env.client.CreateOrGetCorrespondent(ctx, instantiateCorrespondent("New Corp"))
			require.NoError(t, err)
			assert.Equal(t, 42, id)
			assert.Equal(t, 2, *uiRequests, "the defaults are read for every new object")

			tag, corr := posted["/api/tags/"], posted["/api/correspondents/"]
			assert.JSONEq(t, `"new-tag"`, string(tag["name"]))
			assert.JSONEq(t, `"New Corp"`, string(corr["name"]))
			for kind, fields := range map[string]map[string]json.RawMessage{"tag": tag, "correspondent": corr} {
				owner, ok := fields["owner"]
				if tt.wantOwner == "" {
					assert.False(t, ok, "%s: owner key must be left out, got %s", kind, owner)
				} else if assert.True(t, ok, "%s: owner key missing", kind) {
					assert.JSONEq(t, tt.wantOwner, string(owner), kind)
				}
			}
			if tt.wantPerms == "" {
				assert.NotContains(t, tag, "set_permissions")
				assert.JSONEq(t, emptyCorrespondentPermissions, string(corr["set_permissions"]))
			} else {
				assert.JSONEq(t, tt.wantPerms, string(tag["set_permissions"]))
				assert.JSONEq(t, tt.wantPerms, string(corr["set_permissions"]))
			}
		})
	}
}

// The other modes never ask paperless-ngx for UI settings: newTestEnv fails
// the test on any request it has no mock for.
func TestCreatedObjectOwnerOtherModesSkipUISettings(t *testing.T) {
	for _, mode := range []string{"", CreatedObjectOwnerAPIUser, CreatedObjectOwnerNone} {
		t.Run("mode="+mode, func(t *testing.T) {
			env := newTestEnv(t)
			defer env.teardown()
			env.client.CreatedObjectOwner = mode
			posted := captureCreates(t, env, "/api/tags/")

			_, err := env.client.CreateTag(context.Background(), "new-tag")
			require.NoError(t, err)
			assert.NotContains(t, posted["/api/tags/"], "set_permissions")
		})
	}
}

func TestCreateObjectBodyPaperlessDefaultsKeepsExplicitValues(t *testing.T) {
	env := newTestEnv(t)
	defer env.teardown()
	env.client.CreatedObjectOwner = CreatedObjectOwnerPaperlessDefaults
	mockUISettings(t, env, http.StatusOK, `{"settings": {"permissions": {"default_owner": 3, "default_view_groups": [2]}}}`)

	owner := 7
	corr := instantiateCorrespondent("Shared Corp")
	corr.Owner = &owner
	corr.SetPermissions.View.Users = []int{9}
	body, err := env.client.createObjectBody(context.Background(), corr)
	require.NoError(t, err)

	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	assert.JSONEq(t, "7", string(fields["owner"]))
	assert.JSONEq(t, `{"view": {"users": [9], "groups": null}, "change": {"users": null, "groups": null}}`, string(fields["set_permissions"]))
}

func TestLogCreatedObjectDefaults(t *testing.T) {
	previousHooks := log.ReplaceHooks(make(logrus.LevelHooks))
	defer log.ReplaceHooks(previousHooks)
	hook := logtest.NewLocal(log)

	tests := []struct {
		name       string
		uiStatus   int
		uiSettings string
		wantLevel  logrus.Level
		wantText   string
	}{
		{
			name:       "defaults found",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_owner": 3, "default_view_groups": [2]}}}`,
			wantLevel:  logrus.InfoLevel,
			wantText:   "owned by user 3; view: users [] groups [2]; change: users [] groups []",
		},
		{
			name:       "no extra permissions",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {"permissions": {"default_owner": null}}}`,
			wantLevel:  logrus.InfoLevel,
			wantText:   "unowned; no extra permissions",
		},
		{
			name:       "forbidden",
			uiStatus:   http.StatusForbidden,
			uiSettings: `{"detail": "You do not have permission to perform this action."}`,
			wantLevel:  logrus.WarnLevel,
			wantText:   "view permission on UI settings",
		},
		{
			name:       "no defaults set yet",
			uiStatus:   http.StatusOK,
			uiSettings: `{"settings": {}}`,
			wantLevel:  logrus.WarnLevel,
			wantText:   "Settings > Permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook.Reset()
			env := newTestEnv(t)
			defer env.teardown()
			mockUISettings(t, env, tt.uiStatus, tt.uiSettings)

			env.client.logCreatedObjectDefaults(context.Background())

			entry := hook.LastEntry()
			require.NotNil(t, entry)
			assert.Equal(t, tt.wantLevel, entry.Level)
			assert.Contains(t, entry.Message, CreatedObjectOwnerPaperlessDefaults)
			assert.Contains(t, entry.Message, tt.wantText)
		})
	}
}
