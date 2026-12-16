package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"time"
	_ "time/tzdata" // Support TZ on runtime images without system timezone data.

	"github.com/paperstacks.io/paperstacks/internal/common/config"
	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	"github.com/paperstacks.io/paperstacks/internal/common/server/middleware"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	stackApp "github.com/paperstacks.io/paperstacks/internal/stack/application"
	userApp "github.com/paperstacks.io/paperstacks/internal/user/application"
	webauth "github.com/paperstacks.io/paperstacks/internal/web/auth"
)

//go:embed assets/* all:templates
var content embed.FS

var webTemplateFuncs = template.FuncMap{
	"localTime": func(t time.Time) string {
		return t.Local().Format("2006-01-02 15:04")
	},
}

func AddRoute(
	mux *http.ServeMux,
	cfg config.Config,
	logger *slog.Logger,
	paperService *paperApp.PaperService,
	stackService *stackApp.StackService,
	userService *userApp.UserService,
	sessionService commonauth.SessionService,
) error {
	templateFiles, err := templateFiles(content)
	if err != nil {
		return err
	}

	tmpl := template.Must(template.New("").Funcs(webTemplateFuncs).ParseFS(content, templateFiles...))

	assets, err := fs.Sub(content, "assets")
	if err != nil {
		return fmt.Errorf("load web assets: %w", err)
	}

	defaultMiddle := middleware.NewDefault(logger, sessionService)
	requireAuthMiddle := webauth.RequireAuthWebMiddleware()
	authenticated := func(handler http.Handler) http.Handler {
		return defaultMiddle(requireAuthMiddle(handler))
	}

	pageTemplate := func(name string) *template.Template {
		pageTemplate, err := pageTemplateSet(tmpl, name)
		if err != nil {
			panic(fmt.Errorf("load %s page template: %w", name, err))
		}

		return pageTemplate
	}

	// Pages
	homeTmpl := pageTemplate("home/page")
	mux.Handle(http.MethodGet+" /{$}", defaultMiddle(handlePage(homeTmpl, cfg.HankoAPIURL)))

	papersTmpl := pageTemplate("papers/page")
	mux.Handle(http.MethodGet+" /papers", defaultMiddle(handlePage(papersTmpl, cfg.HankoAPIURL)))
	mux.Handle(http.MethodPost+" /papers/search", defaultMiddle(handlePapersSearch(logger, tmpl, paperService)))
	mux.Handle(http.MethodGet+" /papers/{paperUUID}/pdf", authenticated(handlePaperDownloadPDF(logger, paperService)))
	mux.Handle(http.MethodPut+" /papers/{paperUUID}/pdf/annotated", authenticated(handlePaperUploadAnnotatedPDF(logger, paperService)))
	paperPDFTmpl := pageTemplate("papers/pdf")
	mux.Handle(http.MethodGet+" /papers/{paperUUID}/pdf/viewer", authenticated(handlePaperPDFViewer(paperPDFTmpl, cfg.HankoAPIURL, paperService)))
	paperPDFExtractedTmpl := pageTemplate("papers/pdf/extracted")
	mux.Handle(http.MethodGet+" /papers/{paperUUID}/pdf/extracted/viewer", authenticated(handlePaperPDFExtractedViewer(paperPDFExtractedTmpl, cfg.HankoAPIURL, paperService)))
	mux.Handle(http.MethodPost+" /papers/{paperUUID}/pdf/extracted", authenticated(handlePaperPDFExtractedContent(tmpl, paperService)))
	mux.Handle(http.MethodGet+" /papers/{paperUUID}/pdf/extracted/viewer/content", authenticated(handlePaperPDFExtractedContent(tmpl, paperService)))

	stacksMyTmpl := pageTemplate("stacks/page")
	mux.Handle(http.MethodGet+" /stacks", authenticated(handleStacksPage(logger, stacksMyTmpl, cfg.HankoAPIURL, stackService)))
	bibImportTmpl := pageTemplate("stacks/import-biblatex")
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/imports/biblatex", authenticated(handleStacksDetailPage(logger, bibImportTmpl, cfg.HankoAPIURL, stackService)))
	mux.Handle(http.MethodPost+" /stacks/{stackUUID}/imports/biblatex", authenticated(handleStackBibLaTeXImport(logger, tmpl, stackService)))
	stacksCiteTmpl := pageTemplate("stacks/cite")
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/papers/{paperUUID}/citation", authenticated(handleStackPaperCitation(logger, stacksCiteTmpl, cfg.HankoAPIURL, paperService, stackService)))
	stacksDetailTmpl := pageTemplate("stacks/detail")
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}", authenticated(handleStacksDetailPage(logger, stacksDetailTmpl, cfg.HankoAPIURL, stackService)))
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/bibliography/biblatex", authenticated(handleStackBibLaTeXExport(logger, stackService)))
	mux.Handle(http.MethodDelete+" /stacks/{stackUUID}", authenticated(handleStackDelete(logger, tmpl, stackService)))
	mux.Handle(http.MethodPatch+" /stacks/{stackUUID}", authenticated(handleStackVisibilityUpdate(logger, tmpl, stackService)))
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/papers/{paperUUID}", authenticated(handleStackPaperPartial(logger, tmpl, paperService, "stacks/partials/paper-info", cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodDelete+" /stacks/{stackUUID}/papers/{paperUUID}", authenticated(handleStackPaperRemove(logger, tmpl, stackService)))
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/papers/{paperUUID}/metadata", authenticated(handleStackPaperPartial(logger, tmpl, paperService, "stacks/partials/paper-metadata", cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodGet+" /stacks/{stackUUID}/papers/{paperUUID}/metadata/edit", authenticated(handleStackPaperPartial(logger, tmpl, paperService, "stacks/partials/paper-metadata-edit", cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodPatch+" /stacks/{stackUUID}/papers/{paperUUID}/metadata", authenticated(handleStackPaperMetadataSubmit(logger, tmpl, paperService)))
	mux.Handle(http.MethodPut+" /stacks/{stackUUID}/papers/{paperUUID}/pdf", authenticated(handlePaperUploadPDF(logger, tmpl, paperService, cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodDelete+" /stacks/{stackUUID}/papers/{paperUUID}/pdf", authenticated(handlePaperDeletePDF(logger, tmpl, paperService, false, cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodDelete+" /stacks/{stackUUID}/papers/{paperUUID}/pdf/annotated", authenticated(handlePaperDeletePDF(logger, tmpl, paperService, true, cfg.FeaturePDFExtractorEnabled)))
	mux.Handle(http.MethodGet+" /stacks/stats", authenticated(handleStacksStatsByOwner(logger, tmpl, stackService)))
	mux.Handle(http.MethodPost+" /stacks", authenticated(handleStackCreate(logger, tmpl, userService, stackService)))

	settingsTmpl := pageTemplate("settings/page")
	mux.Handle(http.MethodGet+" /settings", authenticated(handleSettingsPage(logger, settingsTmpl, cfg.HankoAPIURL, userService)))
	mux.Handle(http.MethodPost+" /settings/user", authenticated(handleUserSettingsUpdate(logger, tmpl, userService)))

	authTmpl := pageTemplate("auth/page")
	mux.Handle(http.MethodGet+" /auth", defaultMiddle(handlePage(authTmpl, cfg.HankoAPIURL)))
	mux.Handle(http.MethodPost+" /auth/logout", defaultMiddle(handleLogout(logger, sessionService)))

	// Shared partials
	mux.Handle(http.MethodGet+" /partials/sidebar/stacks-list", authenticated(handleSidebarStacks(logger, homeTmpl, stackService)))
	mux.Handle(http.MethodGet+" /partials/toast/not-implemented", defaultMiddle(handlePartialWithoutData(tmpl, "shared/partials/toast/not-implemented")))
	mux.Handle(http.MethodGet+" /partials/toast/changes-saved", defaultMiddle(handlePartialWithoutData(tmpl, "shared/partials/toast/changes-saved")))

	// Static content
	mux.Handle(http.MethodGet+" /assets/", defaultMiddle(http.StripPrefix("/assets/", http.FileServerFS(assets))))

	return nil
}

func templateFiles(content fs.FS) ([]string, error) {
	files := make([]string, 0)
	err := fs.WalkDir(content, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return nil
		}

		switch filepath.Ext(path) {
		case ".html", ".gohtml":
			files = append(files, path)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list web templates: %w", err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("list web templates: no supported templates found")
	}

	slices.Sort(files)

	return files, nil
}

func pageTemplateSet(base *template.Template, pageTemplate string) (*template.Template, error) {
	cloned, err := base.Clone()
	if err != nil {
		return nil, fmt.Errorf("clone web templates: %w", err)
	}

	if _, err := cloned.Parse(`{{ define "page-body" }}{{ template "` + pageTemplate + `" . }}{{ end }}`); err != nil {
		return nil, fmt.Errorf("parse page template alias: %w", err)
	}

	return cloned, nil
}
