package guiapp

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"poseavpn/pkg/config"
	"poseavpn/pkg/ovpn"
	"poseavpn/pkg/rasvpn"
	"poseavpn/pkg/tailscale"
)

var (
	importFilter = runtime.FileFilter{DisplayName: "VPN yapılandırmaları (*.conf, *.ovpn, *.zip)", Pattern: "*.conf;*.ovpn;*.zip"}
	ovpnFilter   = runtime.FileFilter{DisplayName: "OpenVPN (*.ovpn)", Pattern: "*.ovpn"}
	zipFilter    = runtime.FileFilter{DisplayName: "Zip arşivi (*.zip)", Pattern: "*.zip"}
)

const (
	maxConfSize   = 1024 << 10 // 1 MB is plenty for both WireGuard and OpenVPN configs with embedded certs
	maxZipEntries = 2000
	zipMetaFile   = "poseavpn-meta.json"
)

type zipBackupMeta struct {
	ProfileMeta  map[string]ProfileMeta `json:"profile_meta,omitempty"`
	ProfileOrder []string               `json:"profile_order,omitempty"`
}

func validateConfigText(text string) (string, string, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if ovpn.IsOpenVPN(text) {
		if _, err := ovpn.Parse(strings.NewReader(text)); err != nil {
			return "", "", fmt.Errorf("OpenVPN yapılandırması geçersiz: %w", err)
		}
		return "openvpn", ".ovpn", nil
	}
	if rasvpn.IsRASConfig(text) {
		rcfg, err := rasvpn.Parse(strings.NewReader(text))
		if err != nil {
			return "", "", fmt.Errorf("L2TP/IKEv2 yapılandırması geçersiz: %w", err)
		}
		return rcfg.Proto, ".conf", nil
	}
	if tailscale.IsTailscaleConfig(text) {
		if _, err := tailscale.Parse(strings.NewReader(text)); err != nil {
			return "", "", fmt.Errorf("Tailscale yapılandırması geçersiz: %w", err)
		}
		return "tailscale", ".conf", nil
	}
	if _, err := config.Parse(strings.NewReader(text)); err != nil {
		return "", "", fmt.Errorf("yapılandırma geçersiz: %w", err)
	}
	return "wireguard", ".conf", nil
}

// importZip imports every .conf / .ovpn inside a zip archive along with optional
// poseavpn-meta.json (categories, favorites, notes, auto-connect, custom order).
// Subfolder names are used as category if no explicit category exists.
func (a *App) importZip(zipPath string, res *ImportResult) {
	base := filepath.Base(zipPath)

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		res.Errors = append(res.Errors, base+": zip açılamadı: "+err.Error())
		return
	}
	defer r.Close()

	if len(r.File) > maxZipEntries {
		res.Errors = append(res.Errors, fmt.Sprintf("%s: arşivde çok fazla dosya var (%d)", base, len(r.File)))
		return
	}

	var backupMeta zipBackupMeta
	for _, f := range r.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		if strings.EqualFold(path.Base(f.Name), zipMetaFile) && f.UncompressedSize64 <= maxConfSize {
			if rc, oerr := f.Open(); oerr == nil {
				if data, rerr := io.ReadAll(io.LimitReader(rc, maxConfSize)); rerr == nil {
					_ = json.Unmarshal(data, &backupMeta)
				}
				rc.Close()
			}
			break
		}
	}

	found := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		ext := path.Ext(f.Name)
		if !strings.EqualFold(ext, ".conf") && !strings.EqualFold(ext, ".ovpn") {
			continue
		}
		found++
		label := base + "!" + f.Name

		if f.UncompressedSize64 > maxConfSize {
			res.Errors = append(res.Errors, label+": dosya çok büyük")
			continue
		}
		rc, oerr := f.Open()
		if oerr != nil {
			res.Errors = append(res.Errors, label+": "+oerr.Error())
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, maxConfSize+1))
		rc.Close()
		if rerr != nil {
			res.Errors = append(res.Errors, label+": "+rerr.Error())
			continue
		}
		if len(data) > maxConfSize {
			res.Errors = append(res.Errors, label+": dosya çok büyük")
			continue
		}

		origKey := strings.ToLower(cleanName(path.Base(f.Name)))
		name, serr := a.saveProfile(cleanName(path.Base(f.Name)), string(data))
		if serr != nil {
			res.Errors = append(res.Errors, label+": "+serr.Error())
			continue
		}
		res.Imported = append(res.Imported, name)

		// Apply backup metadata or subfolder category
		folderCat := ""
		dirPart := path.Dir(f.Name)
		if dirPart != "." && dirPart != "/" && dirPart != "" {
			parts := strings.Split(strings.Trim(dirPart, "/"), "/")
			if len(parts) > 0 && parts[0] != "" && parts[0] != "." {
				folderCat = strings.TrimSpace(parts[0])
			}
		}

		if m, ok := backupMeta.ProfileMeta[origKey]; ok {
			if m.Category == "" && folderCat != "" {
				m.Category = folderCat
			}
			a.applyImportedMeta(name, m)
		} else if folderCat != "" {
			_ = a.SetProfileMeta(name, folderCat, "")
		}
	}

	if len(backupMeta.ProfileOrder) > 0 {
		a.mu.Lock()
		s := loadSettings()
		if len(s.ProfileOrder) == 0 {
			s.ProfileOrder = backupMeta.ProfileOrder
			saveSettings(s)
		}
		a.mu.Unlock()
	}

	if found == 0 {
		res.Errors = append(res.Errors, base+": arşivde .conf veya .ovpn dosyası yok")
	}
}

func (a *App) applyImportedMeta(name string, m ProfileMeta) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := strings.ToLower(cleanName(name))
	s := loadSettings()
	if s.ProfileMeta == nil {
		s.ProfileMeta = make(map[string]ProfileMeta)
	}
	s.ProfileMeta[key] = m
	saveSettings(s)
}

// ---------------------------------------------------------------- editing

// profilePath resolves a profile name to its file: the library first, then the
// config remembered by the single app.
func profilePath(name string) (string, error) {
	c := filepath.Join(profilesDir(), cleanName(name)+".conf")
	if _, err := os.Stat(c); err == nil {
		return c, nil
	}
	o := filepath.Join(profilesDir(), cleanName(name)+".ovpn")
	if _, err := os.Stat(o); err == nil {
		return o, nil
	}
	if last := loadSettings().LastConfig; last != "" && strings.EqualFold(cleanName(last), cleanName(name)) {
		if _, err := os.Stat(last); err == nil {
			return last, nil
		}
	}
	return "", fmt.Errorf("'%s' profili bulunamadı", name)
}

// tunnelActive reports whether a tunnel with this name is currently up.
func (a *App) tunnelActive(name string) bool {
	list, err := a.client.List()
	if err != nil {
		return false
	}
	for _, t := range list {
		if strings.EqualFold(t.TunnelName, name) {
			return true
		}
	}
	return false
}

// GetProfileText returns the raw .conf text of a profile for the editor.
func (a *App) GetProfileText(name string) (string, error) {
	p, err := profilePath(name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}

// ValidateConfig returns "" when the text is a valid config, else a readable error.
func (a *App) ValidateConfig(text string) string {
	if _, _, err := validateConfigText(text); err != nil {
		return err.Error()
	}
	return ""
}

// SaveProfileText validates and saves an edited config. newName may rename a
// library profile. Editing is refused while the tunnel is up (the change would
// not apply until it reconnects). It returns the final profile name.
func (a *App) SaveProfileText(oldName, newName, text string) (string, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	_, defaultExt, err := validateConfigText(text)
	if err != nil {
		return "", err
	}

	if a.tunnelActive(oldName) {
		return "", fmt.Errorf("önce '%s' tünelini kapatın, sonra kaydedin", oldName)
	}

	src, err := profilePath(oldName)
	if err != nil {
		return "", err
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		newName = cleanName(oldName)
	} else {
		newName = cleanName(newName)
	}
	renamed := !strings.EqualFold(newName, cleanName(oldName))

	ext := filepath.Ext(src)
	if ext == "" {
		ext = defaultExt
	}

	// the config remembered by the single app lives outside the library: edit it in place
	if !inLibrary(src) {
		if renamed {
			return "", fmt.Errorf("kitaplık dışındaki dosya yeniden adlandırılamaz; önce içe aktarın")
		}
		if err := os.WriteFile(src, []byte(text), 0o600); err != nil {
			return "", err
		}
		return cleanName(oldName), nil
	}

	dst := filepath.Join(profilesDir(), newName+ext)
	if renamed {
		if _, err := os.Stat(dst); err == nil {
			return "", fmt.Errorf("'%s' adında bir profil zaten var", newName)
		}
	}
	if err := os.WriteFile(dst, []byte(text), 0o600); err != nil {
		return "", err
	}
	if renamed {
		_ = os.Remove(src)
		a.renameProfileSettings(oldName, newName)
	}
	return newName, nil
}

func (a *App) renameProfileSettings(oldName, newName string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	oldKey := strings.ToLower(cleanName(oldName))
	newKey := strings.ToLower(cleanName(newName))
	if oldKey == newKey {
		return
	}
	s := loadSettings()
	changed := false
	if s.ProfileMeta != nil {
		if m, ok := s.ProfileMeta[oldKey]; ok {
			delete(s.ProfileMeta, oldKey)
			s.ProfileMeta[newKey] = m
			changed = true
		}
	}
	if s.Credentials != nil {
		if c, ok := s.Credentials[oldKey]; ok {
			delete(s.Credentials, oldKey)
			s.Credentials[newKey] = c
			changed = true
		}
	}
	for i, n := range s.ProfileOrder {
		if strings.ToLower(cleanName(n)) == oldKey {
			s.ProfileOrder[i] = newKey
			changed = true
		}
	}
	if changed {
		saveSettings(s)
	}
}

func (a *App) deleteProfileMeta(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := loadSettings()
	changed := false
	key := strings.ToLower(cleanName(name))
	if s.ProfileMeta != nil {
		if _, ok := s.ProfileMeta[key]; ok {
			delete(s.ProfileMeta, key)
			changed = true
		}
	}
	if len(s.ProfileOrder) > 0 {
		filtered := make([]string, 0, len(s.ProfileOrder))
		for _, n := range s.ProfileOrder {
			if strings.ToLower(cleanName(n)) != key {
				filtered = append(filtered, n)
			} else {
				changed = true
			}
		}
		s.ProfileOrder = filtered
	}
	if changed {
		saveSettings(s)
	}
}

// SaveProfileOrder persists a custom profile display order (empty slice resets to A-Z).
func (a *App) SaveProfileOrder(names []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := loadSettings()
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		k := strings.ToLower(cleanName(n))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	s.ProfileOrder = out
	saveSettings(s)
	return nil
}

// ToggleFavorite flips the pinned/starred status for a profile and returns the new state.
func (a *App) ToggleFavorite(name string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := strings.ToLower(cleanName(name))
	s := loadSettings()
	if s.ProfileMeta == nil {
		s.ProfileMeta = make(map[string]ProfileMeta)
	}
	m := s.ProfileMeta[key]
	m.Favorite = !m.Favorite
	if !m.Favorite && !m.AutoConnect && m.Category == "" && m.Note == "" {
		delete(s.ProfileMeta, key)
	} else {
		s.ProfileMeta[key] = m
	}
	saveSettings(s)
	return m.Favorite, nil
}

// ToggleAutoConnect flips auto-connect on startup/drop for a profile and returns the new state.
func (a *App) ToggleAutoConnect(name string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := strings.ToLower(cleanName(name))
	s := loadSettings()
	if s.ProfileMeta == nil {
		s.ProfileMeta = make(map[string]ProfileMeta)
	}
	m := s.ProfileMeta[key]
	m.AutoConnect = !m.AutoConnect
	if !m.Favorite && !m.AutoConnect && m.Category == "" && m.Note == "" {
		delete(s.ProfileMeta, key)
	} else {
		s.ProfileMeta[key] = m
	}
	saveSettings(s)
	return m.AutoConnect, nil
}

// SetProfileMeta updates the company/category label and optional note for a profile.
func (a *App) SetProfileMeta(name, category, note string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := strings.ToLower(cleanName(name))
	s := loadSettings()
	if s.ProfileMeta == nil {
		s.ProfileMeta = make(map[string]ProfileMeta)
	}
	m := s.ProfileMeta[key]
	m.Category = strings.TrimSpace(category)
	m.Note = strings.TrimSpace(note)
	if !m.Favorite && !m.AutoConnect && m.Category == "" && m.Note == "" {
		delete(s.ProfileMeta, key)
	} else {
		s.ProfileMeta[key] = m
	}
	saveSettings(s)
	return nil
}

// GetProfileQR generates a PNG QR code data URL for a WireGuard profile.
func (a *App) GetProfileQR(name string) (string, error) {
	text, err := a.GetProfileText(name)
	if err != nil {
		return "", err
	}
	proto, _, err := validateConfigText(text)
	if err != nil {
		return "", err
	}
	if proto != "wireguard" {
		return "", fmt.Errorf("QR kod şu an yalnızca WireGuard profilleri için desteklenmektedir")
	}
	return config.GenerateQRDataURL(text)
}

// GenerateKeyPair creates a new WireGuard private/public key pair.
func (a *App) GenerateKeyPair() (config.KeyPair, error) {
	return config.GenerateKeyPair()
}

// PublicKeyFromPrivate derives a WireGuard public key from a base64-encoded private key.
func (a *App) PublicKeyFromPrivate(privKey string) (string, error) {
	return config.PublicKeyFromPrivate(privKey)
}

// GeneratePresharedKey generates a 32-byte pre-shared key for WireGuard.
func (a *App) GeneratePresharedKey() (string, error) {
	return config.GeneratePresharedKey()
}

// SetClipboard copies the given text to the system clipboard.
func (a *App) SetClipboard(text string) error {
	if a.ctx != nil {
		return runtime.ClipboardSetText(a.ctx, text)
	}
	return nil
}

// CreateTunnel creates a new WireGuard or OpenVPN profile from text, saves it,
// and selects it immediately.
func (a *App) CreateTunnel(name, text string) (ProfileInfo, error) {
	savedName, err := a.saveProfile(cleanName(name), text)
	if err != nil {
		return ProfileInfo{}, err
	}

	path, err := profilePath(savedName)
	if err != nil {
		return ProfileInfo{}, err
	}

	if a.mode == ModeSingle {
		s := loadSettings()
		s.LastConfig = path
		saveSettings(s)
	}

	active := map[string]bool{}
	if list, err := a.client.List(); err == nil {
		for _, t := range list {
			active[strings.ToLower(t.TunnelName)] = true
		}
	}

	return describe(path, active), nil
}

// ExportProfile lets the user choose a location and saves a single profile file.
func (a *App) ExportProfile(name string) (string, error) {
	src, err := profilePath(name)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("profil okunamadı: %w", err)
	}

	ext := filepath.Ext(src)
	filter := confFilter
	if strings.EqualFold(ext, ".ovpn") {
		filter = ovpnFilter
	}

	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Profili dışa aktar",
		DefaultFilename: filepath.Base(src),
		Filters:         []runtime.FileFilter{filter},
	})
	if err != nil || dest == "" {
		return "", err
	}

	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("dosya yazılamadı: %w", err)
	}
	return filepath.Base(dest), nil
}

// ExportAllZip packages all library profiles (and organization metadata) into a single .zip file.
func (a *App) ExportAllZip() (string, error) {
	timestamp := time.Now().Format("20060102-150405")
	defaultName := fmt.Sprintf("poseavpn-profiller-%s.zip", timestamp)

	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Tüm profilleri zip olarak dışa aktar",
		DefaultFilename: defaultName,
		Filters:         []runtime.FileFilter{zipFilter},
	})
	if err != nil || dest == "" {
		return "", err
	}

	cnt, err := a.exportAllZipToPath(dest)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d profil '%s' dosyasına aktarıldı", cnt, filepath.Base(dest)), nil
}

func (a *App) exportAllZipToPath(dest string) (int, error) {
	entries, err := os.ReadDir(profilesDir())
	if err != nil {
		return 0, fmt.Errorf("profiller okunamadı: %w", err)
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		if strings.EqualFold(ext, ".conf") || strings.EqualFold(ext, ".ovpn") {
			files = append(files, filepath.Join(profilesDir(), e.Name()))
		}
	}

	if len(files) == 0 {
		return 0, fmt.Errorf("dışa aktarılacak profil bulunamadı")
	}

	f, err := os.Create(dest)
	if err != nil {
		return 0, fmt.Errorf("zip oluşturulamadı: %w", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		w, err := zw.Create(filepath.Base(p))
		if err != nil {
			_ = zw.Close()
			return 0, err
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			return 0, err
		}
	}

	// Include organization metadata (favorites, categories, notes, auto-connect, custom order) without credentials
	st := loadSettings()
	if len(st.ProfileMeta) > 0 || len(st.ProfileOrder) > 0 {
		metaBytes, merr := json.MarshalIndent(zipBackupMeta{
			ProfileMeta:  st.ProfileMeta,
			ProfileOrder: st.ProfileOrder,
		}, "", "  ")
		if merr == nil {
			if mw, err := zw.Create(zipMetaFile); err == nil {
				_, _ = mw.Write(metaBytes)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return 0, fmt.Errorf("zip kapatılamadı: %w", err)
	}
	return len(files), nil
}
