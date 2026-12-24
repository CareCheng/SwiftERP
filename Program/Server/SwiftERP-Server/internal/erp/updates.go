package erp

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"swifterp/internal/release"
)

func (a *app) updateRoutes(mux *http.ServeMux, options ServerOptions, administration *sync.Mutex) {
	mux.HandleFunc("GET /api/v1/server/update", a.require("web-admin", func(w http.ResponseWriter, r *http.Request, _ principal, _ authentication) error {
		if options.Updater == nil {
			send(w, 200, map[string]any{"available": false, "version": release.Version})
			return nil
		}
		return updateCall(w, r, options, "GET", "/status", nil, 200)
	}))
	mux.HandleFunc("POST /api/v1/server/update/check", a.require("web-admin", func(w http.ResponseWriter, r *http.Request, _ principal, _ authentication) error {
		var input struct{ Channel string }
		if err := read(w, r, &input); err != nil {
			return err
		}
		if input.Channel != "stable" && input.Channel != "rc" {
			return invalid("更新渠道无效")
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(45 * time.Second))
		return updateCall(w, r, options, "POST", "/check", input, 200)
	}))
	mux.HandleFunc("POST /api/v1/server/update", a.require("web-admin", func(w http.ResponseWriter, r *http.Request, p principal, _ authentication) error {
		var input struct{ ID string }
		if err := read(w, r, &input); err != nil {
			return err
		}
		if len(input.ID) != 26 {
			return invalid("更新计划编号无效")
		}
		administration.Lock()
		defer administration.Unlock()
		if options.Settings.View().RestartRequired {
			return conflict("configuration_pending", "请先重启使已保存的服务配置生效")
		}
		if options.Updater == nil {
			return conflict("updater_unavailable", "此安装尚未使用 SwiftERP 启动器")
		}
		if err := audit(r.Context(), a.db, p.OrgID, p.User.ID, "system.server_update.request",
			input.ID, requestID(r), "requested"); err != nil {
			return err
		}
		return updateCall(w, r, options, "POST", "/start", input, 202)
	}))
}

func updateCall(w http.ResponseWriter, r *http.Request, options ServerOptions, method, path string, input any, status int) error {
	if options.Updater == nil {
		return conflict("updater_unavailable", "此安装尚未使用 SwiftERP 启动器")
	}
	var output json.RawMessage
	if err := options.Updater.Call(r.Context(), method, path, input, &output); err != nil {
		return conflict("update_unavailable", err.Error())
	}
	send(w, status, output)
	return nil
}
