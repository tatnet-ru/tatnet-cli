package cli

import (
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"io"
	"regexp"
	"strings"
)

func newSupabaseCommand(env *Env) *cobra.Command {
	group := &cobra.Command{Use: "supabase", Short: "Управляемые базы Supabase"}
	var limit, offset int
	list := &cobra.Command{Use: "list", Short: "Доступные базы без секретов", Args: cobra.NoArgs, Annotations: ops("supabase_list_databases"), RunE: func(cmd *cobra.Command, _ []string) error {
		if limit < 1 || limit > 200 || offset < 0 {
			return fmt.Errorf("неверные параметры страницы")
		}
		return supabaseCall(cmd, env, "GET", fmt.Sprintf("/supabase?limit=%d&offset=%d", limit, offset), nil)
	}}
	list.Flags().IntVar(&limit, "limit", 50, "размер страницы, до 200")
	list.Flags().IntVar(&offset, "offset", 0, "смещение страницы")
	group.AddCommand(list)
	addEdgeCommands(group, env)
	for _, spec := range []struct{ name, op, desc string }{
		{"get", "get_project", "Состояние и публичный URL базы"},
		{"publishable-keys", "get_publishable_keys", "Публичные ключи клиента"},
		{"functions", "list_edge_functions", "Список Edge Functions"},
		{"function", "get_edge_function", "Исходный код Edge Function"},
		{"logs", "query_logs", "Сообщения PostgreSQL"},
	} {
		var minutes, size, start int
		c := &cobra.Command{Use: spec.name + " <database-id>", Short: spec.desc, Args: cobra.ExactArgs(1), Annotations: ops("supabase_" + spec.op), RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[0])
			if err != nil {
				return fmt.Errorf("укажите UUID базы")
			}
			path := "/supabase/" + id.String()
			switch spec.name {
			case "publishable-keys":
				path += "/publishable-keys"
			case "functions":
				if size < 1 || size > 200 || start < 0 {
					return fmt.Errorf("неверная страница")
				}
				path += fmt.Sprintf("/functions?limit=%d&offset=%d", size, start)
			case "function":
				if ok, _ := regexp.MatchString(`^[A-Za-z0-9_-]{1,128}$`, args[1]); !ok {
					return fmt.Errorf("некорректное имя функции")
				}
				path += "/functions/" + args[1]
			case "logs":
				if size < 1 || size > 100 || minutes < 1 || minutes > 1440 {
					return fmt.Errorf("проверьте --limit и --minutes")
				}
				data, _ := json.Marshal(map[string]int{"limit": size, "minutes": minutes})
				return supabaseCall(cmd, env, "POST", path+"/logs", data)
			}
			return supabaseCall(cmd, env, "GET", path, nil)
		}}
		if spec.name == "function" {
			c.Use += " <slug>"
			c.Args = cobra.ExactArgs(2)
		}
		if spec.name == "logs" || spec.name == "functions" {
			c.Flags().IntVar(&size, "limit", 50, "максимум записей")
		}
		if spec.name == "functions" {
			c.Flags().IntVar(&start, "offset", 0, "смещение")
		}
		if spec.name == "logs" {
			c.Flags().IntVar(&minutes, "minutes", 60, "период в минутах, до 1440")
		}
		group.AddCommand(c)
	}
	for _, write := range []bool{false, true} {
		name, op, short := "query", "query_database", "Один SQL-запрос в режиме только чтения"
		if write {
			name, op, short = "sql", "execute_sql", "SQL от владельца базы; может удалить данные"
		}
		var query string
		var maxRows, timeoutMS int
		var yes bool
		cmd := &cobra.Command{Use: name + " <database-id>", Short: short, Args: cobra.ExactArgs(1), Annotations: ops("supabase_" + op), RunE: func(cmd *cobra.Command, args []string) error {
			id, err := uuid.Parse(args[0])
			if err != nil {
				return fmt.Errorf("укажите UUID базы")
			}
			sql := query
			if sql == "-" {
				raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 100001))
				if err != nil {
					return err
				}
				sql = string(raw)
			}
			if strings.TrimSpace(sql) == "" || len(sql) > 100000 || maxRows < 1 || maxRows > 1000 || timeoutMS < 100 || timeoutMS > 30000 {
				return fmt.Errorf("проверьте SQL, --max-rows и --timeout-ms")
			}
			if write {
				if err := confirm(cmd, yes, "Выполнить SQL с правом изменения и удаления данных в базе %s?", id); err != nil {
					return err
				}
			}
			body, _ := json.Marshal(map[string]any{"sql": sql, "timeout_ms": timeoutMS, "max_rows": maxRows})
			suffix := "query"
			if write {
				suffix = "sql"
			}
			return supabaseCall(cmd, env, "POST", "/supabase/"+id.String()+"/"+suffix, body)
		}}
		cmd.Flags().StringVar(&query, "sql", "", "SQL либо - для чтения из stdin")
		cmd.Flags().IntVar(&maxRows, "max-rows", 100, "строк на запрос, до 1000")
		cmd.Flags().IntVar(&timeoutMS, "timeout-ms", 30000, "таймаут SQL, до 30000 мс")
		if write {
			addYes(cmd, &yes)
		}
		group.AddCommand(cmd)
	}
	return group
}

func supabaseCall(cmd *cobra.Command, env *Env, method, path string, body []byte) error {
	status, _, raw, err := env.rawRequest(cmd, method, path, body, nil)
	if err != nil {
		return fmt.Errorf("%w; результат операции может быть неизвестен, не повторяйте запись автоматически", err)
	}
	if status < 200 || status >= 300 {
		return &APIError{Status: status, Detail: detailOf(raw), Body: raw}
	}
	if method != "POST" || strings.HasSuffix(path, "/logs") {
		return printRaw(cmd, env, raw)
	}
	var result struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if err := printRaw(cmd, env, raw); err != nil {
		return err
	}
	if result.OK != nil && !*result.OK {
		return fmt.Errorf("SQL завершился ошибкой; подробности в ответе")
	}
	return nil
}

func addEdgeCommands(group *cobra.Command, env *Env) {
	path := func(args []string) (string, error) {
		id, err := uuid.Parse(args[0])
		if err != nil {
			return "", fmt.Errorf("укажите UUID базы")
		}
		if ok, _ := regexp.MatchString(`^[a-zA-Z0-9_-]{1,64}$`, args[1]); !ok {
			return "", fmt.Errorf("некорректное имя функции")
		}
		return "/supabase/" + id.String() + "/functions/" + args[1], nil
	}
	var yes, replace bool
	var entry string
	deploy := &cobra.Command{Use: "deploy-function <database-id> <slug>", Short: "Опубликовать Edge Function из JSON-объекта файлов в stdin", Args: cobra.ExactArgs(2), Annotations: ops("supabase_deploy_edge_function"), RunE: func(cmd *cobra.Command, args []string) error {
		base, err := path(args)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4<<20))
		if err != nil {
			return err
		}
		var files map[string]string
		if len(raw) >= 4<<20 || json.Unmarshal(raw, &files) != nil || len(files) > 64 {
			return fmt.Errorf("передайте JSON-объект из 1–64 файлов через stdin")
		}
		if _, ok := files[entry]; !ok {
			return fmt.Errorf("нет файла %s", entry)
		}
		action := "Создать"
		if replace {
			action = "Полностью заменить"
		}
		if err := confirm(cmd, yes, "%s функцию %s в базе %s? Код получит доступ к секретам и служебному ключу проекта.", action, args[1], args[0]); err != nil {
			return err
		}
		body, _ := json.Marshal(map[string]any{"entrypoint_path": entry, "files": files, "replace": replace})
		return supabaseCall(cmd, env, "POST", base+"/deploy", body)
	}}
	deploy.Flags().StringVar(&entry, "entrypoint", "index.ts", "путь к основному файлу")
	deploy.Flags().BoolVar(&replace, "replace", false, "заменить все файлы существующей функции")
	addYes(deploy, &yes)
	status := &cobra.Command{Use: "function-build <database-id> <slug> <build-id>", Short: "Статус сборки Edge Function", Args: cobra.ExactArgs(3), Annotations: ops("supabase_get_edge_build"), RunE: func(cmd *cobra.Command, args []string) error {
		base, err := path(args)
		if err != nil {
			return err
		}
		id, err := uuid.Parse(args[2])
		if err != nil {
			return fmt.Errorf("укажите UUID сборки")
		}
		return supabaseCall(cmd, env, "GET", base+"/builds/"+id.String(), nil)
	}}
	group.AddCommand(deploy, status)
}
