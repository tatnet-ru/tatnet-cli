package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeAPI — подставной сервер /v1. Проверяет заголовок авторизации и
// отдаёт страничные конверты того же вида, что и настоящий API.
type fakeAPI struct {
	t        *testing.T
	requests []string
	lastBody map[string]any
	vms      int
}

func (f *fakeAPI) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tn_live_тест" {
			f.t.Errorf("запрос без ключа или с чужим: %q", got)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.requests = append(f.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/account":
			writeJSON(w, map[string]any{"account_id": "acc-1", "key_id": "key-1",
				"policy": []any{map[string]any{"effect": "allow", "actions": []any{"*"}, "resources": []any{"*"}}}})
		case r.URL.Path == "/account/balance":
			writeJSON(w, map[string]any{"currency": "RUB", "balance": "0", "credits": "300",
				"credits_unlocked": false, "available": "0", "real_topup_min": "100"})
		case r.URL.Path == "/projects":
			writeJSON(w, page([]any{
				map[string]any{"id": "11111111-1111-1111-1111-111111111111", "name": "прод"},
				map[string]any{"id": "22222222-2222-2222-2222-222222222222", "name": "тест"},
			}, 0, 100))
		// Плоские пути приложений (api#1060): список по аккаунту с фильтром
		// проекта и приложение по id — проект в адресе не нужен.
		case r.URL.Path == "/apps" && r.Method == http.MethodGet:
			apps := []any{
				map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "name": "web",
					"project_id": "11111111-1111-1111-1111-111111111111", "status": "active", "app_type": "frontend"},
				map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2", "name": "api",
					"project_id": "22222222-2222-2222-2222-222222222222", "status": "active", "app_type": "backend"},
			}
			if pid := r.URL.Query().Get("project_id"); pid != "" {
				var only []any
				for _, a := range apps {
					if a.(map[string]any)["project_id"] == pid {
						only = append(only, a)
					}
				}
				apps = only
			}
			writeJSON(w, page(apps, 0, 100))
		case r.URL.Path == "/projects/11111111-1111-1111-1111-111111111111/apps/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1" && r.Method == http.MethodPatch:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.lastBody = body
			writeJSON(w, map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "name": "web",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "active",
				"source_type": "docker_image", "docker_image": body["docker_image"], "repo_full_name": body["docker_image"]})
		case r.URL.Path == "/apps/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1" && r.Method == http.MethodGet:
			writeJSON(w, map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "name": "web",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "active"})
		case r.URL.Path == "/projects/11111111-1111-1111-1111-111111111111/apps/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1" && r.Method == http.MethodGet:
			writeJSON(w, map[string]any{"id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "name": "web",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "active", "primary_domain": "web.tatnet.app"})
		case strings.HasSuffix(r.URL.Path, "/vms") && r.Method == http.MethodGet:
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			var data []any
			for i := offset; i < offset+limit && i < f.vms; i++ {
				data = append(data, map[string]any{
					// project_id — как у реального V1VM: без него резолвер не знает,
					// по какому адресу действовать, и падает закрыто.
					"id": fmt.Sprintf("vm-%03d", i), "name": fmt.Sprintf("web-%d", i),
					"project_id": "11111111-1111-1111-1111-111111111111",
					"hostname":   fmt.Sprintf("web-%d", i), "status": "running",
					"vcpu": 2, "mem": 2048, "disk_size": 20,
					"ipv4_addresses": []any{"10.0.0." + strconv.Itoa(i%250)},
				})
			}
			writeJSON(w, page(data, offset, limit))
		case (r.URL.Path == "/pg-clusters" || r.URL.Path == "/valkey-clusters") && r.Method == http.MethodGet:
			writeJSON(w, page([]any{map[string]any{"id": "db-000", "name": "main",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "running"}}, 0, 100))
		case r.URL.Path == "/projects/11111111-1111-1111-1111-111111111111/pg-clusters/db-000" && r.Method == http.MethodGet:
			writeJSON(w, map[string]any{"id": "db-000", "name": "main",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "running"})
		case r.URL.Path == "/projects/11111111-1111-1111-1111-111111111111/valkey-clusters/db-000/plan" && r.Method == http.MethodPut:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.lastBody = body
			writeJSON(w, map[string]any{"id": "db-000", "name": "main",
				"project_id": "11111111-1111-1111-1111-111111111111", "status": "resizing"})
		case strings.HasSuffix(r.URL.Path, "/pg-clusters/db-000/apps-access") && r.Method == http.MethodPut:
			json.NewDecoder(r.Body).Decode(&f.lastBody)
			writeJSON(w, map[string]any{"id": "db-000", "apps_access": f.lastBody["enabled"]})
		case strings.HasSuffix(r.URL.Path, "/pg-clusters/db-000/access") && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&f.lastBody)
			writeJSON(w, map[string]any{"operation_id": "access-1"})
		case strings.HasSuffix(r.URL.Path, "/pg-clusters/db-000/read-replicas") && r.Method == http.MethodPut:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.lastBody = body
			writeJSON(w, map[string]any{"id": "db-000", "read_replica_count": body["read_replica_count"], "read_host": "db.pg.test", "read_port": 5433, "read_replicas_pending": true})
		case strings.HasSuffix(r.URL.Path, "/subscription") && r.Method == http.MethodGet:
			writeJSON(w, map[string]any{"period_type": "1h", "auto_renew": true})
		case strings.HasSuffix(r.URL.Path, "/subscription") && r.Method == http.MethodPatch:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.lastBody = body
			writeJSON(w, body)
		case strings.HasSuffix(r.URL.Path, "/stop"):
			writeJSON(w, map[string]any{"status": "stopping", "message": "принято"})
		case r.URL.Path == "/vpcs":
			writeJSON(w, page([]any{map[string]any{"id": "vpc-1", "name": "сеть"}}, 0, 100))
		case r.URL.Path == "/ssh-keys" && r.Method == http.MethodPost:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			writeJSON(w, map[string]any{"id": "key-9", "name": body["name"], "public_key": body["public_key"]})
		default:
			w.WriteHeader(http.StatusNotFound)
			writeJSON(w, map[string]any{"detail": "нет такого адреса: " + r.URL.Path})
		}
	})
}

func writeJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

func page(data []any, offset, limit int) map[string]any {
	if data == nil {
		data = []any{}
	}
	return map[string]any{"count": len(data), "data": data, "limit": limit, "offset": offset}
}

// run выполняет команду CLI против подставного сервера.
func run(t *testing.T, srv *httptest.Server, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("TATNET_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("TATNET_API_KEY", "tn_live_тест")
	t.Setenv("TATNET_BASE_URL", srv.URL)
	t.Setenv("TATNET_PROJECT", "")
	t.Setenv("TATNET_PROFILE", "")
	t.Setenv("TATNET_OUTPUT", "")

	var out, errOut bytes.Buffer
	root := NewRootCommand("test")
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func TestE2EAccount(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "account")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "acc-1") {
		t.Fatalf("аккаунт не выведен: %q", out)
	}
}

// Бонусы ещё не открыты: команда обязана сказать, сколько пополнить, а не
// показать «доступно 0» без объяснения.
func TestE2EAccountBalance(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "account", "balance")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"доступно", "бонусы", "300", "нет", "пополнить, чтобы открыть бонусы", "100"} {
		if !strings.Contains(out, want) {
			t.Fatalf("нет %q в выводе:\n%s", want, out)
		}
	}
	if got := api.requests[len(api.requests)-1]; got != "GET /account/balance?" {
		t.Fatalf("запрос: %q", got)
	}

	out, _, err = run(t, srv, "account", "balance", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["available"] != "0" {
		t.Fatalf("json: %v %q", err, out)
	}
}

// Проект указан именем: CLI обязан сам превратить его в идентификатор.
func TestE2EProjectResolvedByName(t *testing.T) {
	api := &fakeAPI{t: t, vms: 3}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "vm", "list", "-p", "прод")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "web-0") {
		t.Fatalf("список ВМ пуст: %q", out)
	}
	var sawProjects, sawVMs bool
	for _, r := range api.requests {
		if strings.HasPrefix(r, "GET /projects?") {
			sawProjects = true
		}
		// С api#1060 список идёт плоским путём, а проект — фильтром. Гарантия
		// теста прежняя: имя проекта разрешено в ИДЕНТИФИКАТОР, и в запрос ушёл
		// именно он, а не имя.
		if strings.HasPrefix(r, "GET /vms?") && strings.Contains(r, "project_id=11111111-1111-1111-1111-111111111111") {
			sawVMs = true
		}
	}
	if !sawProjects || !sawVMs {
		t.Fatalf("имя проекта не разрешено в идентификатор: %v", api.requests)
	}
}

// Список длиннее страницы должен вычитываться целиком.
func TestE2EListReadsEveryPage(t *testing.T) {
	api := &fakeAPI{t: t, vms: 230}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "vm", "list", "-p", "прод", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var items []any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("вывод не разбирается: %v", err)
	}
	if len(items) != 230 {
		t.Fatalf("вычитано %d ВМ из 230 — список оборван на странице", len(items))
	}
}

// Разрушающее действие без терминала обязано требовать --yes, а не
// соглашаться молча.
func TestE2EDestructiveNeedsConfirmation(t *testing.T) {
	api := &fakeAPI{t: t, vms: 1}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	_, _, err := run(t, srv, "vm", "delete", "web-0", "-p", "прод")
	if err == nil {
		t.Fatal("удаление прошло без подтверждения")
	}
	if !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("отказ не объяснил, чего не хватает: %v", err)
	}
	for _, r := range api.requests {
		if strings.HasPrefix(r, "DELETE ") {
			t.Fatalf("несмотря на отказ, запрос ушёл: %s", r)
		}
	}
}

func TestE2EPowerAction(t *testing.T) {
	api := &fakeAPI{t: t, vms: 1}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "vm", "stop", "web-0", "-p", "прод")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "stopping") {
		t.Fatalf("результат действия не выведен: %q", out)
	}
	// Адрес, а не только вывод: раньше тест проходил и на /projects/-/…,
	// потому что подставной сервер принимал любой путь, кончающийся на /stop.
	want := "POST /projects/11111111-1111-1111-1111-111111111111/vms/vm-000/stop"
	if !hasRequest(api.requests, want) {
		t.Fatalf("действие ушло не туда, ждали %q: %v", want, api.requests)
	}
}

func hasRequest(reqs []string, prefix string) bool {
	for _, r := range reqs {
		if strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// Отказ API должен доходить до пользователя причиной, а не кодом.
func TestE2EAPIErrorReachesUser(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	_, _, err := run(t, srv, "dns", "zone", "list")
	if err == nil {
		t.Fatal("отказ сервера принят за успех")
	}
	if !strings.Contains(err.Error(), "нет такого адреса") {
		t.Fatalf("причина отказа потеряна: %v", err)
	}
}

// Escape hatch обязан доставать то, для чего своей команды нет.
func TestE2EAPIEscapeHatch(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "api", "/vpcs")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "сеть") {
		t.Fatalf("ответ не выведен: %q", out)
	}
}

// Несуществующий адрес не должен уезжать в сеть: он отсекается контрактом.
func TestE2EAPIRejectsUnknownPathBeforeSending(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	_, _, err := run(t, srv, "api", "/vpc")
	if err == nil {
		t.Fatal("несуществующий адрес принят")
	}
	if len(api.requests) != 0 {
		t.Fatalf("запрос ушёл, несмотря на отказ: %v", api.requests)
	}
	if !strings.Contains(err.Error(), "/vpcs") {
		t.Errorf("отказ не подсказал верный адрес: %v", err)
	}
}

// Тело из -f должно уезжать своими типами и доходить до сервера.
func TestE2EAPIPostsTypedBody(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "api", "/ssh-keys", "-X", "POST",
		"-f", "name=ноутбук", "-f", "public_key=ssh-ed25519 AAAA")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ноутбук") {
		t.Fatalf("ответ не выведен: %q", out)
	}
}

// Без ключа команда обязана объяснить, как его задать, а не отдать 401.
func TestE2ENoKeyExplainsItself(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	t.Setenv("TATNET_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	t.Setenv("TATNET_API_KEY", "")
	t.Setenv("TATNET_BASE_URL", srv.URL)

	root := NewRootCommand("test")
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"account"})
	err := root.Execute()
	if err == nil {
		t.Fatal("без ключа команда отработала")
	}
	if !strings.Contains(err.Error(), "tatnet auth login") {
		t.Fatalf("отказ не объяснил, что делать: %v", err)
	}
}

// Проект не задан нигде — команда обязана сказать это словами.
func TestE2EMissingProjectIsExplained(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	// Проверяется на create, а не на list: с api#1060 список без проекта —
	// законный запрос по всему аккаунту, а создание по-прежнему требует
	// проект, и отказ обязан назвать недостающее. Обязательные флаги заданы,
	// чтобы упало именно на проекте, а не на валидации флагов cobra.
	_, _, err := run(t, srv, "vm", "create", "--name", "x", "--image", "i",
		"--plan", "p", "--cluster", "c", "--user", "u")
	if err == nil {
		t.Fatal("создание без проекта отработало")
	}
	if !strings.Contains(err.Error(), "--project") {
		t.Fatalf("отказ не назвал недостающее: %v", err)
	}
}

// Команды про приложение больше не требуют проекта: приложение находится по
// имени через плоский /apps, проект узнаётся из него (api#1060).
func TestE2EAppGetWithoutProject(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "app", "get", "web")
	if err != nil {
		t.Fatalf("app get без проекта: %v", err)
	}
	if !strings.Contains(out, "web") {
		t.Errorf("в выводе нет найденного приложения:\n%s", out)
	}
	joined := strings.Join(api.requests, "\n")
	if !strings.Contains(joined, "GET /apps?") {
		t.Errorf("приложение должно искаться через плоский /apps, запросы:\n%s", joined)
	}
	if strings.Contains(joined, "GET /projects?") {
		t.Errorf("без проекта список проектов не нужен — а он запрошен:\n%s", joined)
	}
	if !strings.Contains(joined, "GET /projects/11111111-1111-1111-1111-111111111111/apps/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1") {
		t.Errorf("проект должен быть взят из найденного приложения:\n%s", joined)
	}
}

func TestE2EAppGetByIdWithoutProject(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	if _, _, err := run(t, srv, "app", "get", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1"); err != nil {
		t.Fatalf("app get по id без проекта: %v", err)
	}
	joined := strings.Join(api.requests, "\n")
	if !strings.Contains(joined, "GET /apps/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1?") {
		t.Errorf("по id приложение берётся напрямую, без списка:\n%s", joined)
	}
	if strings.Contains(joined, "GET /apps?") {
		t.Errorf("по id список не нужен, а он запрошен:\n%s", joined)
	}
}

func TestE2EAppListAccountWideAndByProject(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	out, _, err := run(t, srv, "app", "list")
	if err != nil {
		t.Fatalf("app list без проекта: %v", err)
	}
	if !strings.Contains(out, "web") || !strings.Contains(out, "api") {
		t.Errorf("без проекта ждали оба приложения аккаунта:\n%s", out)
	}

	api.requests = nil
	out, _, err = run(t, srv, "app", "list", "-p", "прод")
	if err != nil {
		t.Fatalf("app list с проектом: %v", err)
	}
	if !strings.Contains(out, "web") || strings.Contains(out, "\napi") {
		t.Errorf("с проектом ждали только его приложения:\n%s", out)
	}
	joined := strings.Join(api.requests, "\n")
	if !strings.Contains(joined, "project_id=11111111-1111-1111-1111-111111111111") {
		t.Errorf("проект должен уйти фильтром в плоский /apps:\n%s", joined)
	}
}

// ВМ, Postgres и Valkey — те же правила, что у приложений (api#1060):
// проект не требуется, он узнаётся из найденного ресурса.
func TestE2EVMActionWithoutProject(t *testing.T) {
	api := &fakeAPI{t: t, vms: 1}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	if _, _, err := run(t, srv, "vm", "stop", "web-0"); err != nil {
		t.Fatalf("vm stop без проекта: %v", err)
	}
	if !hasRequest(api.requests, "GET /vms?") {
		t.Errorf("ВМ должна искаться плоским /vms: %v", api.requests)
	}
	if hasRequest(api.requests, "GET /projects?") {
		t.Errorf("без -p список проектов не нужен, а он запрошен: %v", api.requests)
	}
	if !hasRequest(api.requests, "POST /projects/11111111-1111-1111-1111-111111111111/vms/vm-000/stop") {
		t.Errorf("проект должен взяться из найденной ВМ: %v", api.requests)
	}
}

func TestE2EPGAppsAccess(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()
	for _, mode := range []string{"on", "off"} {
		if _, _, err := run(t, srv, "pg", "apps-access", "main", mode); err != nil || api.lastBody["enabled"] != (mode == "on") {
			t.Fatal(err, api.lastBody)
		}
	}
}

func TestE2EPGGetWithoutProject(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	if _, _, err := run(t, srv, "pg", "get", "main"); err != nil {
		t.Fatalf("pg get без проекта: %v", err)
	}
	if !hasRequest(api.requests, "GET /pg-clusters?") || hasRequest(api.requests, "GET /projects?") {
		t.Errorf("кластер должен искаться плоским путём без списка проектов: %v", api.requests)
	}
	if !hasRequest(api.requests, "GET /projects/11111111-1111-1111-1111-111111111111/pg-clusters/db-000") {
		t.Errorf("проект должен взяться из найденного кластера: %v", api.requests)
	}
}

// valkey plan появилась в этом же изменении: операция была в api, а CLI её не
// выводил, и гейт покрытия держал её красной.
func TestE2EValkeyPlan(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	if _, _, err := run(t, srv, "valkey", "plan", "main", "vk1.2g"); err != nil {
		t.Fatalf("valkey plan: %v", err)
	}
	if !hasRequest(api.requests, "PUT /projects/11111111-1111-1111-1111-111111111111/valkey-clusters/db-000/plan") {
		t.Fatalf("смена тарифа ушла не туда: %v", api.requests)
	}
	if api.lastBody["plan_id"] != "vk1.2g" {
		t.Fatalf("в теле не тот тариф: %v", api.lastBody)
	}
}

// --image уходит в PATCH полем docker_image и только им: остальные поля
// обновления не прислали — сервер их не тронет.
func TestE2EAppUpdateImage(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()

	img := "ghcr.io/org/web:0123abc"
	out, _, err := run(t, srv, "app", "update", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "--image", img)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.lastBody) != 1 || api.lastBody["docker_image"] != img {
		t.Fatalf("тело PATCH: %v", api.lastBody)
	}
	if !strings.Contains(out, img) {
		t.Fatalf("новый образ не выведен:\n%s", out)
	}
}

func TestE2EAppUpdateBranchWithoutDeploy(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()
	_, _, err := run(t, srv, "app", "update", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1", "--branch", "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(api.lastBody) != 1 || api.lastBody["branch"] != "main" {
		t.Fatalf("unexpected branch PATCH: %v", api.lastBody)
	}
	for _, req := range api.requests {
		if strings.HasPrefix(req, "POST ") {
			t.Fatalf("branch change must not deploy: %v", api.requests)
		}
	}
}

func TestE2EPostgresReadReplicas(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()
	out, _, err := run(t, srv, "pg", "read-replicas", "main", "--count", "2", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	if api.lastBody["read_replica_count"] != float64(2) || !strings.Contains(out, "read_replicas_pending") {
		t.Fatalf("lost desired count or readiness: %s", out)
	}
	_, _, err = run(t, srv, "pg", "read-replicas", "main", "--count", "6")
	if err == nil {
		t.Fatal("invalid count accepted")
	}
}

func TestE2EVmSubscriptionPreservesFalseAndCalendarPeriod(t *testing.T) {
	api := &fakeAPI{t: t, vms: 1}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()
	if _, _, err := run(t, srv, "vm", "subscription", "get", "web-0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, srv, "vm", "subscription", "update", "web-0", "--period-type", "1m", "--auto-renew=false"); err != nil {
		t.Fatal(err)
	}
	if api.lastBody["period_type"] != "1m" || api.lastBody["auto_renew"] != false {
		t.Fatalf("subscription patch: %v", api.lastBody)
	}
	if _, _, err := run(t, srv, "vm", "subscription", "update", "web-0", "--period-type", "30d"); err == nil {
		t.Fatal("invalid period accepted")
	}
}

func TestPostgresAccessCommands(t *testing.T) {
	api := &fakeAPI{t: t}
	srv := httptest.NewServer(api.handler())
	defer srv.Close()
	out, _, err := run(t, srv, "pg", "access", "create-database", "main", "reports", "analyst", "-o", "json")
	if err != nil || !strings.Contains(out, "access-1") || api.lastBody["owner"] != "analyst" || api.lastBody["action"] != "create_database" || api.lastBody["name"] != "reports" {
		t.Fatal(err, out, api.lastBody)
	}
	_, _, err = run(t, srv, "pg", "access", "drop-database", "main", "reports")
	if err == nil || api.lastBody["action"] == "drop_database" {
		t.Fatal("unconfirmed deletion")
	}
}
