package cli

import (
	"encoding/json"
	"net/url"

	"github.com/spf13/cobra"
)

func pgAccessCommand(env *Env) *cobra.Command {
	root := &cobra.Command{Use: "access", Short: "Пользователи, базы и права PostgreSQL"}
	for _, spec := range []struct{ use, action, field, help string }{
		{"list <кластер>", "", "", "Пользователи, базы и результат последней операции"},
		{"create-user <кластер> <имя>", "create_user", "", "Создать пользователя и показать пароль один раз"},
		{"reset-password <кластер> <имя>", "reset_password", "", "Сменить пароль пользователя и показать его один раз"},
		{"drop-user <кластер> <имя>", "drop_user", "", "Удалить пользователя без удаления зависимостей"},
		{"create-database <кластер> <база> <владелец>", "create_database", "owner", "Создать базу"},
		{"change-owner <кластер> <база> <владелец>", "change_owner", "owner", "Сменить владельца базы"},
		{"drop-database <кластер> <база>", "drop_database", "", "Безвозвратно удалить базу и её данные"},
		{"read-only <кластер> <имя> <база>", "read_only", "database", "Выдать чтение в public"},
		{"read-write <кластер> <имя> <база>", "read_write", "database", "Выдать чтение и запись в public"},
		{"revoke <кластер> <имя> <база>", "revoke", "database", "Отозвать прямые права профиля в public"},
	} {
		var yes bool
		n := 2
		if spec.field != "" {
			n = 3
		}
		if spec.action == "" {
			n = 1
		}
		needsConfirm := spec.action != "" && spec.action != "create_user" && spec.action != "create_database"
		sub := &cobra.Command{Use: spec.use, Short: spec.help, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
			_, project, id, err := env.pgTarget(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			path := "/projects/" + url.PathEscape(project) + "/pg-clusters/" + url.PathEscape(id) + "/access"
			if spec.action == "" {
				return requestRawJSON(env, cmd, "GET", path, nil)
			}
			if needsConfirm {
				if err := confirm(cmd, yes, "%s — %s (%s)?", spec.help, args[1], args[0]); err != nil {
					return err
				}
			}
			body := map[string]string{"action": spec.action, "name": args[1]}
			if spec.field != "" {
				body[spec.field] = args[2]
			}
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			return requestRawJSON(env, cmd, "POST", path, raw)
		}}
		if needsConfirm {
			addYes(sub, &yes)
		}
		root.AddCommand(sub)
	}
	return root
}
