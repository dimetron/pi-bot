package bluegreen

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Advertising reports which of the given tailnet names (e.g. "kagent")
// have an Ingress on t whose status shows a ts.net hostname. The operator
// sets it only once a proxy advertises the Service (spec 107 §5.4a).
func Advertising(ctx context.Context, k Kube, t Target, names []string) (map[string]bool, error) {
	raw, err := k.Output(ctx, t, "get", "ingress", "-A", "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			Spec struct {
				TLS []struct {
					Hosts []string `json:"hosts"`
				} `json:"tls"`
			} `json:"spec"`
			Status struct {
				LoadBalancer struct {
					Ingress []struct {
						Hostname string `json:"hostname"`
					} `json:"ingress"`
				} `json:"loadBalancer"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	got := map[string]bool{}
	for _, name := range names {
		got[name] = false
	}
	for _, ing := range list.Items {
		for _, tls := range ing.Spec.TLS {
			for _, h := range tls.Hosts {
				if _, wanted := got[h]; !wanted {
					continue
				}
				for _, lb := range ing.Status.LoadBalancer.Ingress {
					if strings.HasPrefix(lb.Hostname, h+".") {
						got[h] = true
					}
				}
			}
		}
	}
	return got, nil
}

// WaitAdvertising polls until every name is advertised on t or the
// timeout passes.
func WaitAdvertising(ctx context.Context, k Kube, t Target, names []string, every, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		got, err := Advertising(ctx, k, t, names)
		if err == nil {
			var waiting []string
			for _, n := range names {
				if !got[n] {
					waiting = append(waiting, n)
				}
			}
			if len(waiting) == 0 {
				return nil
			}
			err = fmt.Errorf("not advertised yet: %s", strings.Join(waiting, ", "))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s after %s: %w", t, timeout, err)
		case <-time.After(every):
		}
	}
}

// MinFreeMiB is the least free memory on the k3s host before a second
// cluster is started (spec 107 §5.7).
const MinFreeMiB = 3072

// CheckMemory reads `free -m` on an ssh host and refuses below MinFreeMiB.
func CheckMemory(ctx context.Context, r Runner, sshHost string) (int, error) {
	var out strings.Builder
	if err := r.Run(ctx, nil, &out, "ssh", sshHost, "free -m"); err != nil {
		return 0, err
	}
	for _, line := range strings.Split(out.String(), "\n") {
		f := strings.Fields(line)
		if len(f) >= 7 && f[0] == "Mem:" {
			avail, err := strconv.Atoi(f[6])
			if err != nil {
				return 0, fmt.Errorf("parsing free -m: %w", err)
			}
			if avail < MinFreeMiB {
				return avail, fmt.Errorf("%s has %d MiB available, need %d", sshHost, avail, MinFreeMiB)
			}
			return avail, nil
		}
	}
	return 0, fmt.Errorf("no Mem: line in free -m on %s", sshHost)
}
