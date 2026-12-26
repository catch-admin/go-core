package feature_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/lang"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"go.catchadmin.com/catchadmin"
	"go.catchadmin.com/catchadmin/api"
	"go.catchadmin.com/catchadmin/plugin"
)

func translatedPlugin(id, zh, en string) plugin.Entry {
	return plugin.Entry{
		Manifest: plugin.Manifest{ID: id, Version: "1.0.0"},
		Plugin: plugin.Definition{Locales: fstest.MapFS{
			"lang/zh-CN.json": {Data: []byte(zh)},
			"lang/en.json":    {Data: []byte(en)},
		}},
	}
}

func TestMessagesBelongToHostAndPlugin(t *testing.T) {
	host := func(entries ...plugin.Entry) *laraveltest.Client {
		return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(entries...)}}, laraveltest.Env(map[string]string{
			"DATABASE_URL": "", "APP_LOCALE": "zh-CN", "APP_FALLBACK_LOCALE": "zh-CN",
			"SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
		}))
	}
	first := host(translatedPlugin("notes", `{"title":"标题","missing":"回退"}`,
		`{"title":"Title","items":{"one":"One note","other":":count notes"}}`),
		translatedPlugin("docs", `{"title":"文档"}`, `{"title":"Docs"}`))
	second := host(translatedPlugin("notes", `{"title":"第二个宿主"}`, `{}`))
	ctx := lang.WithLocale(first.Context(), "en-US")
	for key, want := range map[string]string{"notes.title": "Title", "docs.title": "Docs", "notes.missing": "回退", "notes.unknown": "notes.unknown"} {
		if got := lang.Get(ctx, key); got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
	if lang.Get(first.Context(), "notes.title") != "标题" || lang.Get(second.Context(), "notes.title") != "第二个宿主" {
		t.Fatal("locale or messages leaked between hosts")
	}
	for count, want := range map[int]string{1: "One note", 2: "2 notes"} {
		if got := lang.Choice(ctx, count, "notes.items", "notes.items"); got != want {
			t.Errorf("count %d: %q", count, got)
		}
	}
}

func TestApplicationOverridesNamespacedPluginTranslation(t *testing.T) {
	notes := translatedPlugin("notes", `{"title":"标题"}`, `{"title":"Title","body":"Body"}`)
	c := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{catchadmin.ServiceProvider(notes)},
		Translations: fstest.MapFS{
			"en.json": {Data: []byte(`{"notes.title":"Heading"}`)},
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_LOCALE": "en", "APP_BASE_PATH": t.TempDir()}))
	ctx := c.Context()
	for key, want := range map[string]string{"notes.title": "Heading", "notes.body": "Body", "title": "title"} {
		if got := lang.Get(ctx, key); got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
}

func TestLegacyPluginTranslationDirectory(t *testing.T) {
	notes := translatedPlugin("notes", `{}`, `{}`)
	notes.Plugin.Locales = fstest.MapFS{
		"locales/en.json": {Data: []byte(`{"title":"Notes"}`)},
	}
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(notes)}},
		laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_LOCALE": "en"}))
	if got := lang.Get(c.Context(), "notes.title"); got != "Notes" {
		t.Errorf("legacy translation: %q", got)
	}
}

func TestDuplicatePluginLocalesStopRegistration(t *testing.T) {
	notes := translatedPlugin("notes", `{}`, `{}`)
	notes.Plugin.Locales.(fstest.MapFS)["lang/zh-cn.json"] = &fstest.MapFile{Data: []byte(`{}`)}
	_, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(nil),
		Packages: []laravel.Package{catchadmin.ServiceProvider(notes)},
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate locale zh-CN") {
		t.Fatalf("duplicate locale: %v", err)
	}
}

func TestInvalidPluginMessagesStopRegistration(t *testing.T) {
	for _, raw := range []string{`{`, `null`, `{"  ":"x"}`, `{"a":"x","a":"y"}`, `{"a.b":"x","a":{"b":"y"}}`, `{"bad":"{{.Name"}`} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Env:      config.NewEnv(nil),
			Packages: []laravel.Package{catchadmin.ServiceProvider(translatedPlugin("notes", raw, `{}`))},
		})
		if err == nil || !strings.Contains(err.Error(), "notes") || !strings.Contains(err.Error(), "zh-CN.json") {
			t.Errorf("invalid messages %s: %v", raw, err)
		}
	}
}

type noteInput struct {
	Name string `json:"name"`
	Code string `json:"code"`
}

func (f *noteInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required.Message("notes.name_required")),
		rule.Field(&f.Code, rule.Max(3)).Label("notes.code"),
	)
}

type sizedUpload struct{ validation.File }

func (sizedUpload) Size() int64 { return 3 * 1024 }

func TestLocalizedValidationRules(t *testing.T) {
	notes := translatedPlugin("notes",
		`{"title":"标题","tag":"标签","alias":"别名"}`,
		`{"title":"title","tag":"tag","alias":"alias"}`)
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider(notes)}},
		laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_LOCALE": "zh-CN", "APP_FALLBACK_LOCALE": "zh-CN"}))
	ctx := c.Context()
	input := struct {
		Title string          `json:"title"`
		Limit int             `json:"limit"`
		Tags  []string        `json:"tags"`
		File  validation.File `json:"file"`
		Alias string          `json:"alias"`
		Pass  string          `json:"pass"`
	}{"abc", 3, []string{"", "abc", "a"}, sizedUpload{}, "xyz", "abc"}
	shared := []validation.Rule{rule.Bail, rule.Max(2), rule.Min(5)}
	fields := []validation.FieldRules{
		rule.Field(&input.Title, shared...).Label("notes.title"),
		rule.Field(&input.Limit, shared...).Label("限额"),
		rule.Field(&input.Tags, rule.Max(2), rule.When(true, rule.Each(rule.Bail, rule.Required, rule.Max(2)).Label("notes.tag"))),
		rule.Field(&input.File, rule.Max(2)).Label("文件"),
		rule.Field(&input.Alias, rule.When(false, rule.Max(1)), rule.Same(&input.Title)).Label("notes.alias"),
		rule.Field(&input.Pass, rule.Password.Min(4).Numbers()).Label("密码"),
	}
	got, err := validation.Validate(ctx, &input, fields...)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"title":  {"标题不能超过 2 个字符"},
		"limit":  {"限额不能大于 2"},
		"tags":   {"tags最多包含 2 项"},
		"tags.0": {"请填写标签"},
		"tags.1": {"标签不能超过 2 个字符"},
		"file":   {"文件不能超过 2 KB"},
		"alias":  {"别名必须与标题一致"},
		"pass":   {"密码不能少于 4 个字符", "密码至少包含一个数字"},
	} {
		if !slices.Equal(got.Messages(path), want) {
			t.Errorf("%s: got %q, want %q", path, got.Messages(path), want)
		}
	}
	en, err := validation.Validate(lang.WithLocale(ctx, "en"), &input, fields...)
	if err != nil || !slices.Equal(en.Messages("tags.1"), []string{"The tag field must not exceed 2 characters."}) {
		t.Fatalf("reused rules: %v, %v", en, err)
	}
	if _, ok := shared[1].(rule.Check); !ok {
		t.Fatal("localized a caller-owned rule slice in place")
	}
}

func TestLocalizedValidationPreservesCustomErrors(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{catchadmin.ServiceProvider()}},
		laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_LOCALE": "zh-CN", "APP_FALLBACK_LOCALE": "zh-CN"}))
	form := struct{ Name string }{"abc"}
	got, err := validation.Validate(c.Context(), &form, rule.Field(&form.Name,
		rule.Max(1).Message("custom :max"),
		rule.Func(func(_ context.Context, f validation.Field) error { return f.Fail("business") }),
	))
	if err != nil || len(got) != 1 || !slices.Equal(got[0].Messages, []string{"custom 1", "business"}) {
		t.Fatalf("custom messages: %v, %v", got, err)
	}
	cause := errors.New("query failed")
	_, err = validation.Validate(c.Context(), &form, rule.Field(&form.Name,
		rule.Message(rule.Func(func(context.Context, validation.Field) error { return cause }), "notes.name_required"),
	))
	if !errors.Is(err, cause) {
		t.Fatalf("lost non-validation error: %v", err)
	}
}

func noteNameTaken(name string) error {
	return api.FieldError("name", "notes.taken", "name", name)
}

func TestPluginErrorTranslations(t *testing.T) {
	notes := translatedPlugin("notes",
		`{"items":":count 条记录","changed":"记录已更新","taken":":name已存在","name_required":"请填写名称","code":"编码"}`,
		`{"items":{"one":"One item","other":":count items"},"changed":"Record changed","taken":":name is taken","name_required":"Enter a name","code":"code"}`)
	changed := api.NewError(http.StatusConflict, "notes.changed")
	conflict := api.BusinessError("notes.changed")
	unknown := api.NewError(http.StatusForbidden, "notes.unknown")
	notes.Plugin.Routes = func(router *routing.Router) {
		router.Get("/change", func(r *web.Request) *web.Response {
			return api.Fail(fmt.Errorf("private context: %w", changed))
		}).Name("notes.change")
		router.Get("/business", func(r *web.Request) *web.Response {
			return api.Fail(conflict)
		}).Name("notes.business")
		items := api.BusinessError("notes.items")
		router.Get("/items", func(r *web.Request) *web.Response {
			return api.Fail(items.WithCount(2))
		}).Name("notes.items")
		router.Get("/field", func(r *web.Request) *web.Response {
			return api.Fail(noteNameTaken("Ada"))
		}).Name("notes.field")
		router.Get("/limit", func(r *web.Request) *web.Response {
			return api.Fail(api.PageSizeLimit(50))
		}).Name("notes.limit")
		router.Post("/input", func(r *web.Request) *web.Response {
			if _, err := r.Validate[noteInput](); err != nil {
				return api.Fail(err)
			}
			return api.OK(nil)
		}).Name("notes.input")
		router.Get("/limited", func(r *web.Request) *web.Response {
			return web.Fail(&web.Error{Status: 429, Header: http.Header{"Retry-After": {"60"}}})
		}).Name("notes.limited")
		router.Get("/fault", func(r *web.Request) *web.Response {
			return api.Fail(errors.Join(errors.New("private cause"), changed), 503)
		}).Name("notes.fault")
		router.Get("/unknown", func(r *web.Request) *web.Response {
			return api.Fail(unknown)
		}).Name("notes.unknown")
	}
	c, _ := newAnnouncementHost(t, laravel.Routes{}, notes)
	c.Command("catch:plugin:enable notes").AssertSuccessful()
	zh := c.WithHeader("Accept-Language", "zh-CN")
	en := c.WithHeader("Accept-Language", "en-US")
	c.GetJSON("/admin/change").AssertConflict().AssertJSONPath("msg", "记录已更新")
	c.WithHeader("Accept-Language", "fr, en-US;q=0.8, zh;q=0.3").GetJSON("/admin/change").AssertConflict().AssertJSONPath("msg", "Record changed")
	en.GetJSON("/admin/change").AssertConflict().AssertExactJSON(map[string]any{"code": 409, "msg": "Record changed", "data": nil})
	en.GetJSON("/admin/business").AssertOK().AssertExactJSON(map[string]any{"code": 400, "msg": "Record changed", "data": nil})
	en.GetJSON("/admin/items").AssertOK().AssertJSONPath("msg", "2 items")
	zh.GetJSON("/admin/items").AssertOK().AssertJSONPath("msg", "2 条记录")
	zh.GetJSON("/admin/limit").AssertUnprocessable().AssertExactJSON(map[string]any{"code": 422, "msg": "每页最多 50 条", "data": nil})
	en.GetJSON("/admin/limit").AssertUnprocessable().AssertJSONPath("msg", "A page may contain at most 50 records.")
	zh.GetJSON("/admin/field").AssertUnprocessable().AssertJSONPath("msg", "Ada已存在").AssertJSONPath("data.name.0", "Ada已存在")
	en.GetJSON("/admin/field").AssertUnprocessable().AssertJSONPath("data.name.0", "Ada is taken")
	en.PostJSON("/admin/input", map[string]string{"code": "abcd"}).AssertUnprocessable().
		AssertJSONPath("msg", "Enter a name").AssertJSONPath("data.name.0", "Enter a name").AssertJSONPath("data.code.0", "The code field must not exceed 3 characters.")
	zh.PostJSON("/admin/input", map[string]string{"code": "abcd"}).AssertUnprocessable().
		AssertJSONPath("msg", "请填写名称").AssertJSONPath("data.code.0", "编码不能超过 3 个字符")
	zh.GetJSON("/admin/limited").AssertStatus(429).AssertHeader("Retry-After", "60").AssertJSONPath("msg", "请求过于频繁，请稍后重试")
	zh.GetJSON("/admin/fault").AssertStatus(503).AssertJSONPath("msg", "服务暂时不可用，请稍后重试").AssertDontSee("private").AssertDontSee("记录已更新")
	c.GetJSON("/admin/unknown").AssertForbidden().AssertJSONPath("msg", "无权执行此操作")
	zh.GetJSON("/admin/unknown").AssertForbidden().AssertJSONPath("msg", "无权执行此操作")
}
