package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/bulletins"
	"github.com/linsderos/linsder/server/internal/grib"
	"github.com/linsderos/linsder/server/internal/prop"
	"github.com/linsderos/linsder/server/internal/radiofax"
	"github.com/linsderos/linsder/server/internal/sysinfo"
)

func (s *Server) hfRoutes(mux *http.ServeMux, read, admin func(string, http.HandlerFunc)) {
	read("GET /api/activity", s.handleActivity)

	if s.x.Radiofax != nil {
		read("GET /api/radiofax", s.handleRadiofax)
		admin("POST /api/radiofax/capture", s.handleRadiofaxCapture)
		admin("POST /api/radiofax/stop", s.handleRadiofaxStop)
		admin("POST /api/radiofax/{id}/reprocess", s.handleRadiofaxReprocess)
		admin("DELETE /api/radiofax/{id}", s.handleRadiofaxDelete)
		read("GET /media/radiofax/{id}/{file}", s.handleRadiofaxMedia)
	}
	if s.x.Bulletins != nil {
		read("GET /api/bulletins", s.handleBulletins)
		admin("POST /api/bulletins/listen", s.handleBulletinsListen)
		admin("POST /api/bulletins/stop", s.handleBulletinsStop)
		admin("DELETE /api/bulletins/{id}", s.handleBulletinsDelete)
		read("GET /api/export/bulletins.csv", s.handleExportBulletinsCSV)
		read("GET /api/export/bulletins.txt", s.handleExportBulletinsTXT)
	}
	if s.x.Grib != nil {
		read("GET /api/grib", s.handleGribList)
		admin("POST /api/grib/upload", s.handleGribUpload)
		admin("POST /api/grib/fetch", s.handleGribFetch)
		read("GET /api/grib/{id}/download", s.handleGribDownload)
		admin("DELETE /api/grib/{id}", s.handleGribDelete)
		admin("POST /api/hfpacket/listen", s.handleHFPacketListen)
		admin("POST /api/hfpacket/stop", s.handleHFPacketStop)
	}
	if s.x.Prop != nil {
		read("GET /api/prop", s.handleProp)
		admin("POST /api/prop/refresh", s.handlePropRefresh)
	}
	_ = mux
}

// ---------- activity ----------

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	st := s.RefreshSysInfo()
	rep := sysinfo.Activity(s.dataDir, st, s.demo)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  rep.Status,
		"history": rep.History,
		"folders": rep.Folders,
		"procs":   rep.Procs,
		"stats":   s.st.GetStats(),
		"radio":   s.orch.Status(),
	})
}

// ---------- radiofax ----------

func (s *Server) handleRadiofax(w http.ResponseWriter, r *http.Request) {
	charts := s.x.Radiofax.List()
	if charts == nil {
		charts = []radiofax.Chart{}
	}
	cfg := s.cfg.Get().Radiofax
	writeJSON(w, http.StatusOK, map[string]any{
		"charts":        charts,
		"progress":      s.x.Radiofax.Progress(),
		"stations":      radiofax.Stations,
		"schedule":      s.x.Radiofax.BuildSchedule(time.Now().UTC()),
		"storage_bytes": s.x.Radiofax.StorageBytes(),
		"max_mb":        cfg.MaxStorageMB,
		"config":        cfg,
	})
}

func (s *Server) handleRadiofaxCapture(w http.ResponseWriter, r *http.Request) {
	var req radiofax.CaptureReq
	if err := decodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	if err := s.x.Radiofax.StartCapture(req); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRadiofaxStop(w http.ResponseWriter, r *http.Request) {
	s.x.Radiofax.Stop()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRadiofaxReprocess(w http.ResponseWriter, r *http.Request) {
	var p radiofax.RenderParams
	if err := decodeJSON(r, &p); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	ch, err := s.x.Radiofax.Reprocess(r.Context(), r.PathValue("id"), p)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleRadiofaxDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.x.Radiofax.Delete(r.PathValue("id")); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRadiofaxMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	file := r.PathValue("file")
	if id == "" || file == "" || strings.ContainsAny(id+file, `/\`) || strings.Contains(id, "..") || strings.Contains(file, "..") {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	switch file {
	case "chart.png", "thumb.jpg", "audio.wav":
	default:
		http.NotFound(w, r)
		return
	}
	baseDir, err := filepath.Abs(filepath.Join(s.dataDir, "radiofax"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	target := filepath.Clean(filepath.Join(baseDir, id, file))
	if !strings.HasPrefix(target, baseDir+string(filepath.Separator)) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if file == "audio.wav" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+id+`.wav"`)
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFile(w, r, target)
}

// ---------- bulletins ----------

func (s *Server) handleBulletins(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 200
	if l := q.Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	items := s.x.Bulletins.List(q.Get("mode"), q.Get("q"), limit)
	if items == nil {
		items = []bulletins.Bulletin{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bulletins": items,
		"partial":   s.x.Bulletins.Partial(),
		"presets":   bulletins.Presets,
		"config":    s.cfg.Get().Bulletins,
	})
}

func (s *Server) handleBulletinsListen(w http.ResponseWriter, r *http.Request) {
	var req bulletins.ListenReq
	if err := decodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	if err := s.x.Bulletins.Listen(req); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleBulletinsStop(w http.ResponseWriter, r *http.Request) {
	s.x.Bulletins.Stop()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleBulletinsDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.x.Bulletins.Delete(r.PathValue("id")); err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleExportBulletinsCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="bulletins-`+time.Now().UTC().Format("20060102-1504")+`.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write([]string{"time_utc", "mode", "freq_mhz", "header", "category", "alert", "label", "text"})
	for _, b := range s.x.Bulletins.List(r.URL.Query().Get("mode"), r.URL.Query().Get("q"), 500) {
		_ = out.Write([]string{
			b.Timestamp.UTC().Format(time.RFC3339), b.Mode, strconv.FormatFloat(b.FreqMHz, 'f', 4, 64),
			cell(b.Header), cell(b.Category), strconv.FormatBool(b.Alert), cell(b.Label), cell(b.Text),
		})
	}
	out.Flush()
}

func (s *Server) handleExportBulletinsTXT(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="bulletins-`+time.Now().UTC().Format("20060102-1504")+`.txt"`)
	for _, b := range s.x.Bulletins.List(r.URL.Query().Get("mode"), r.URL.Query().Get("q"), 500) {
		fmt.Fprintf(w, "=== %s | %s | %.4f MHz | %s %s ===\n%s\n\n",
			b.Timestamp.UTC().Format("2006-01-02 15:04Z"), strings.ToUpper(b.Mode), b.FreqMHz, b.Header, b.Category, b.Text)
	}
}

// ---------- grib & winlink ----------

func (s *Server) handleGribList(w http.ResponseWriter, r *http.Request) {
	entries, lastErr := s.x.Grib.List()
	if entries == nil {
		entries = []grib.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files":    entries,
		"gateways": grib.Gateways,
		"error":    lastErr,
		"config":   s.cfg.Get().Grib,
	})
}

func (s *Server) handleGribUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, grib.MaxUploadBytes+1024*1024)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		fail(w, http.StatusBadRequest, errors.New("upload too large or invalid form"))
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("missing file field"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, grib.MaxUploadBytes+1))
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	e, err := s.x.Grib.Save(hdr.Filename, "upload", data)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleGribFetch(w http.ResponseWriter, r *http.Request) {
	e, err := s.x.Grib.FetchGFS()
	if err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleGribDownload(w http.ResponseWriter, r *http.Request) {
	e, path, err := s.x.Grib.FilePath(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	safeName := strings.ReplaceAll(filepath.Base(e.Filename), `"`, "")
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeName+`"`)
	http.ServeFile(w, r, path)
}

func (s *Server) handleGribDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.x.Grib.Delete(r.PathValue("id")); err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleHFPacketListen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FreqMHz float64 `json:"freq_mhz"`
		Minutes int     `json:"minutes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	if req.FreqMHz <= 0 {
		req.FreqMHz = 14.103
	}
	if req.Minutes < 1 || req.Minutes > 60 {
		req.Minutes = 15
	}
	if st := s.orch.Status(); s.orch.Busy() && st.Mode != "hf_packet" {
		fail(w, http.StatusConflict, fmt.Errorf("receiver is busy with %s", st.Label))
		return
	}
	s.orch.Preempt("hf_packet", time.Now().Add(time.Duration(req.Minutes)*time.Minute), map[string]string{
		"freq": strconv.FormatFloat(req.FreqMHz, 'f', 4, 64),
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleHFPacketStop(w http.ResponseWriter, r *http.Request) {
	s.orch.Release("hf_packet")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- propagation reports ----------

func (s *Server) handleProp(w http.ResponseWriter, r *http.Request) {
	d := s.x.Prop.Get()
	if d.Spots == nil {
		d.Spots = []prop.Spot{}
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handlePropRefresh(w http.ResponseWriter, r *http.Request) {
	if err := s.x.Prop.Refresh(); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, s.x.Prop.Get())
}
