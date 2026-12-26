package frankenphp

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pm/internal/pmdir"
)

// reloadTimeout bounds the restart request: FrankenPHP answers once the
// workers are back, and a worker that boots slowly takes a few seconds.
const reloadTimeout = 30 * time.Second

// Reload restarts a running worker-mode site's workers, so they boot the
// application again from the files on disk. It asks the site's own admin
// endpoint on loopback (Octane is started with --admin-port=port+1000),
// the same restart `octane:reload` performs, without stopping the server:
// the process, its port and the connections it holds all stay.
func Reload(paths pmdir.Paths, site string, port int) error {
	if !Running(paths, site) {
		return fmt.Errorf("%s's FrankenPHP server is not running", site)
	}
	// Held so an Ensure that is restarting the server can't swap it
	// from under the request.
	lock, err := lockSite(paths, site)
	if err != nil {
		return err
	}
	defer lock.unlock()

	url := "http://127.0.0.1:" + strconv.Itoa(port+1000) + "/frankenphp/workers/restart"
	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: reloadTimeout}).Do(req)
	if err != nil {
		return fmt.Errorf("reloading %s's workers: %w", site, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("reloading %s's workers: %s: %s", site, resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}
