package snap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestSnapParsersStoreAndBuildTx(t *testing.T) {
	listRaw := `Name      Version   Rev    Tracking       Publisher   Notes
core22    20240823  1612   latest/stable  canonical*  base
firefox   132.0-1   5134   latest/stable  mozilla*    -
`
	inst := parseSnapList(listRaw)
	if len(inst) != 2 || !inst[0].Protected || inst[1].Protected || inst[1].Key.Name != "firefox" {
		t.Fatalf("unexpected parseSnapList: %+v", inst)
	}

	refRaw := `Name     Version  Rev   Size   Publisher  Notes
firefox  133.0-1  5200  275MB  mozilla*   -
`
	ups := parseSnapRefreshList(refRaw, map[string]string{"firefox": "132.0-1"})
	if len(ups) != 1 || ups[0].CurrentVersion != "132.0-1" || ups[0].NewVersion != "133.0-1" || ups[0].DownloadSize == 0 {
		t.Fatalf("unexpected parseSnapRefreshList: %+v", ups)
	}

	infoRaw := `name:      firefox
summary:   Mozilla Firefox web browser
publisher: Mozilla
store-url: https://snapcraft.io/firefox
license:   MPL-2.0
installed: 132.0-1 (5134) 288MB -
`
	info := parseSnapInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "snap", Repo: "snap", Name: "firefox"}})
	if !info.DetailLoaded || !info.Installed || info.InstalledVersion != "132.0-1" {
		t.Fatalf("unexpected parseSnapInfo: %+v", info)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"name":"code","snap":{"title":"Visual Studio Code","summary":"Code editing. Redefined.","version":"1.95.0"},"revision":{"version":"1.95.0","confinement":"classic","download":{"size":120000000}}}]}`))
	}))
	defer srv.Close()

	sock := filepath.Join(t.TempDir(), "snapd.socket")
	_ = os.WriteFile(sock, nil, 0o600)
	p := NewProvider(Options{
		StoreURL:   srv.URL,
		SocketPath: sock,
		Caps:       backend.SystemCapabilities{HasSnap: true},
	})
	if !p.Available(context.Background()) {
		t.Fatalf("expected Available=true when snap binary + socket present")
	}
	res, err := parseStoreFind(strings.NewReader(`{"results":[{"name":"code","snap":{"title":"VS Code","summary":"Editor"},"revision":{"version":"1.95","confinement":"classic"}}]}`))
	if err != nil || len(res) != 1 || res[0].ExtendedData != "classic" {
		t.Fatalf("unexpected parseStoreFind: %+v err=%v", res, err)
	}
	specs, err := p.BuildTx([]backend.TxAction{{Op: backend.OpInstall, Pkg: res[0]}}, false, false)
	if err != nil || len(specs) != 1 || !strings.Contains(specs[0].CommandLine(), "snap install --classic code") {
		t.Fatalf("unexpected BuildTx for classic snap: %+v err=%v", specs, err)
	}
}
