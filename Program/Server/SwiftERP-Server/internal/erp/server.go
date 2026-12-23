package erp

import (
	"crypto/subtle"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"sync"

	"swifterp/internal/launcher"
	"swifterp/internal/serverconfig"
)

type ServerOptions struct {
	Web              fs.FS
	Updater          *launcher.Client
	Settings         *serverconfig.Store
	SetupKey         string
	FinishSetup      func() error
	AccountKey       []byte
	AndroidOrigins   []string
	AssetLinks       []byte
	AppleAssociation []byte
}

func (a *app) serverRoutes(mux *http.ServeMux, options ServerOptions) {
	mux.HandleFunc("GET /api/v1/setup", a.handle(func(w http.ResponseWriter, r *http.Request) error {
		initialized, err := Initialized(r.Context(), a.db)
		if err != nil {
			return err
		}
		send(w, 200, struct {
			Required bool `json:"required"`
		}{options.SetupKey != "" && !initialized})
		return nil
	}))
	var setup sync.Mutex
	mux.HandleFunc("POST /api/v1/setup", a.handle(func(w http.ResponseWriter, r *http.Request) error {
		if !a.browserRequest(r) {
			return forbidden
		}
		var input struct{ Key, Organization, Username, Password string }
		if err := read(w, r, &input); err != nil {
			return err
		}
		if options.SetupKey == "" {
			return conflict("setup_complete", "服务器已完成初始化")
		}
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(input.Key)), []byte(options.SetupKey)) != 1 {
			return problem{403, "invalid_setup_key", "首次设置密钥不正确"}
		}
		setup.Lock()
		defer setup.Unlock()
		ctx := r.Context()
		initialized, err := Initialized(ctx, a.db)
		if err != nil {
			return err
		}
		if initialized {
			return conflict("setup_complete", "服务器已完成初始化")
		}
		err = Bootstrap(ctx, a.db, input.Organization, "Asia/Shanghai", input.Username, input.Password)
		if errors.Is(err, errInitialized) {
			return conflict("setup_complete", "服务器已完成初始化")
		}
		if errors.Is(err, errBootstrapInput) {
			return invalid(err.Error())
		}
		if err != nil {
			return err
		}
		if options.FinishSetup != nil {
			if err := options.FinishSetup(); err != nil {
				log.Printf("清理首次设置密钥: %v", err)
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}))
	if options.Settings == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/server/settings", a.require("admin", func(w http.ResponseWriter, _ *http.Request, _ principal, auth authentication) error {
		if !auth.browser {
			return forbidden
		}
		a.respondSettings(w, options.Settings.View())
		return nil
	}))
	var administration sync.Mutex
	a.updateRoutes(mux, options, &administration)
	mux.HandleFunc("PUT /api/v1/server/settings", a.require("admin", func(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
		if !auth.browser {
			return forbidden
		}
		var request struct {
			serverconfig.Input
			Origin *string `json:"origin"`
		}
		if err := read(w, r, &request); err != nil {
			return err
		}
		if request.Origin == nil {
			return invalid("请提供访问地址，留空时使用本机地址")
		}
		request.Input.Origin = *request.Origin
		administration.Lock()
		defer administration.Unlock()
		if options.Updater != nil {
			var status launcher.Status
			if err := options.Updater.Call(r.Context(), "GET", "/status", nil, &status); err != nil {
				return err
			}
			if status.State == "preparing" || status.State == "maintenance" {
				return conflict("update_in_progress", "请等待服务端更新完成")
			}
		}
		value, err := options.Settings.Save(request.Input, strings.Trim(r.Header.Get("If-Match"), "\""), func(path string) error {
			return checkDatabase(r.Context(), path)
		})
		if errors.Is(err, serverconfig.ErrVersion) {
			return problem{412, "version_mismatch", err.Error()}
		}
		var configurationError serverconfig.Invalid
		if errors.As(err, &configurationError) {
			return invalid(configurationError.Error())
		}
		if err != nil {
			return err
		}
		if err := audit(r.Context(), a.db, p.OrgID, p.User.ID, "system.server_settings.update", "", requestID(r), "success"); err != nil {
			log.Printf("request %s server settings audit: %v", requestID(r), err)
		}
		a.respondSettings(w, value)
		return nil
	}))
}

func (a *app) respondSettings(w http.ResponseWriter, settings serverconfig.Settings) {
	settings.RPID = a.security.rp
	w.Header().Set("ETag", `"`+settings.Version+`"`)
	send(w, 200, settings)
}
