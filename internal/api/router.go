package api

import (
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"

	"coldreach/frontend"
)

// NewRouter wires all standard-library Go 1.22+ HTTP routes and the embedded SPA fallback.
func NewRouter(h *Handler) (http.Handler, error) {
	distFS, err := frontend.Dist()
	if err != nil {
		return nil, err
	}
	return NewRouterWithFS(h, distFS), nil
}

// NewRouterWithFS wires routes with a custom frontend filesystem (handy for testing).
func NewRouterWithFS(h *Handler, distFS fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", h.Healthz)
	mux.HandleFunc("GET /api/doctor", h.Doctor)

	mux.HandleFunc("POST /api/profile/parse", h.ParseProfile)
	mux.HandleFunc("POST /api/profile/upload", h.ParseProfile)
	mux.HandleFunc("POST /api/profile/sample/{key}", h.LoadSampleProfile)
	mux.HandleFunc("GET /api/profile/current", h.GetCurrentProfile)
	mux.HandleFunc("PUT /api/profile/current", h.UpdateCurrentProfile)

	mux.HandleFunc("GET /api/matches", h.ListMatches)
	mux.HandleFunc("GET /api/startups", h.ListStartups)
	mux.HandleFunc("GET /api/founders/{id}", h.GetFounder)
	mux.HandleFunc("POST /api/founders/{id}/verify", h.VerifyFounder)

	mux.HandleFunc("POST /api/drafts/generate", h.GenerateDraft)
	mux.HandleFunc("PUT /api/drafts/{id}", h.UpdateDraft)

	mux.HandleFunc("POST /api/outreach/send", h.SendOutreach)
	mux.HandleFunc("GET /api/outreach", h.ListOutreach)
	mux.HandleFunc("PATCH /api/outreach/{id}", h.UpdateOutreach)

	// Return clean JSON 404 for unknown /api/* paths rather than falling back to index.html.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "api route not found")
	})

	fileServer := http.FileServer(http.FS(distFS))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		cleaned := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if cleaned == "" || cleaned == "." || cleaned == "index.html" {
			serveIndexHTML(w, distFS)
			return
		}
		if f, err := distFS.Open(cleaned); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				if strings.HasPrefix(cleaned, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		serveIndexHTML(w, distFS)
	})

	return mutationOriginGuard(mux)
}

func mutationOriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
				writeError(w, http.StatusForbidden, "cross-origin mutation blocked")
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && r.Host != "" {
				if u, err := url.Parse(origin); err == nil && u.Host != "" {
					reqHost := r.Host
					if h, _, splitErr := net.SplitHostPort(reqHost); splitErr == nil {
						reqHost = h
					}
					if !strings.EqualFold(u.Hostname(), reqHost) {
						writeError(w, http.StatusForbidden, "origin mismatch")
						return
					}
				}
			}
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			if ct != "" {
				isMultipartUpload := (r.URL.Path == "/api/profile/parse" || r.URL.Path == "/api/profile/upload") && strings.HasPrefix(ct, "multipart/form-data")
				if !isMultipartUpload && !strings.HasPrefix(ct, "application/json") {
					writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func serveIndexHTML(w http.ResponseWriter, distFS fs.FS) {
	raw, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "frontend bundle missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
