package bluegreen

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Postgres is where kagent keeps sessions, tasks, schedules and
// checkpoints (and, inferred, Substrate's tables).
var Postgres = struct{ Namespace, Deployment string }{"kagent", "kagent-postgresql"}

// Writers are the Deployments that write to that database. They are scaled
// to 0 on the receiving side during a restore, then back.
var Writers = []SecretRef{ // Namespace, Name of a Deployment
	{"kagent", "kagent-controller"},
	{"ate-system", "ate-controller"},
	{"ate-system", "ate-api-server"},
}

// MoveDB streams every database from one cluster's Postgres into the
// other's with pg_dump -Fc | pg_restore --clean. The dump goes pod to pod
// through this process's memory and never touches disk (spec 107 §6).
func MoveDB(ctx context.Context, k Kube, from, to Target, log io.Writer) error {
	fromC, err := pgContainer(ctx, k, from)
	if err != nil {
		return err
	}
	toC, err := pgContainer(ctx, k, to)
	if err != nil {
		return err
	}
	dbs, err := databases(ctx, k, from, fromC)
	if err != nil {
		return err
	}
	replicas, err := scaleDown(ctx, k, to, log)
	defer func() {
		// Put the writers back even when the restore failed.
		for ref, n := range replicas {
			if n > 0 {
				k.Run(context.WithoutCancel(ctx), to, nil, io.Discard, "-n", ref.Namespace, "scale", "deployment", ref.Name, "--replicas="+strconv.Itoa(n))
				fmt.Fprintf(log, "scaled %s back to %d\n", ref, n)
			}
		}
	}()
	if err != nil {
		return err
	}
	for _, db := range dbs {
		if err := ensureDB(ctx, k, to, toC, db); err != nil {
			return err
		}
		if err := streamDB(ctx, k, from, fromC, to, toC, db); err != nil {
			return err
		}
		fmt.Fprintf(log, "restored database %s\n", db)
	}
	return nil
}

func pgContainer(ctx context.Context, k Kube, t Target) (string, error) {
	out, err := k.Output(ctx, t, "-n", Postgres.Namespace, "get", "deployment", Postgres.Deployment,
		"-o", "jsonpath={.spec.template.spec.containers[0].name}")
	if err != nil {
		return "", fmt.Errorf("finding Postgres on %s: %w", t, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// pgExec runs a shell command in the Postgres container as its superuser.
func pgExec(container, script string) []string {
	return []string{"-n", Postgres.Namespace, "exec", "-i", "deployment/" + Postgres.Deployment, "-c", container,
		"--", "sh", "-c", script}
}

const pgUser = `-U "${POSTGRES_USER:-postgres}"`

func databases(ctx context.Context, k Kube, t Target, c string) ([]string, error) {
	out, err := k.Output(ctx, t, pgExec(c,
		`psql `+pgUser+` -d postgres -Atc "select datname from pg_database where not datistemplate and datname <> 'postgres' order by 1"`)...)
	if err != nil {
		return nil, fmt.Errorf("listing databases on %s: %w", t, err)
	}
	var dbs []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			dbs = append(dbs, l)
		}
	}
	if len(dbs) == 0 {
		return nil, fmt.Errorf("no databases found on %s", t)
	}
	return dbs, nil
}

func ensureDB(ctx context.Context, k Kube, t Target, c, db string) error {
	q := shellJoin([]string{db})
	return k.Run(ctx, t, nil, io.Discard, pgExec(c,
		`psql `+pgUser+` -d postgres -Atc "select 1 from pg_database where datname = '`+db+`'" | grep -q 1 || createdb `+pgUser+` `+q)...)
}

func streamDB(ctx context.Context, k Kube, from Target, fromC string, to Target, toC, db string) error {
	q := shellJoin([]string{db})
	pr, pw := io.Pipe()
	dumpErr := make(chan error, 1)
	go func() {
		err := k.Run(ctx, from, nil, pw, pgExec(fromC, `pg_dump `+pgUser+` -Fc `+q)...)
		pw.CloseWithError(err)
		dumpErr <- err
	}()
	restore := k.Run(ctx, to, pr, io.Discard, pgExec(toC,
		`pg_restore `+pgUser+` --clean --if-exists --no-owner --exit-on-error -d `+q)...)
	pr.CloseWithError(io.ErrClosedPipe)
	if err := <-dumpErr; err != nil {
		return fmt.Errorf("dumping %s on %s: %w", db, from, err)
	}
	if restore != nil {
		return fmt.Errorf("restoring %s on %s: %w", db, to, restore)
	}
	return nil
}

// scaleDown stops the writers and returns how many replicas each had.
func scaleDown(ctx context.Context, k Kube, t Target, log io.Writer) (map[SecretRef]int, error) {
	had := map[SecretRef]int{}
	for _, ref := range Writers {
		out, err := k.Output(ctx, t, "-n", ref.Namespace, "get", "deployment", ref.Name,
			"-o", "jsonpath={.spec.replicas}", "--ignore-not-found")
		if err != nil {
			return had, err
		}
		n, _ := strconv.Atoi(string(bytes.TrimSpace(out)))
		if n == 0 {
			continue
		}
		if err := k.Run(ctx, t, nil, io.Discard, "-n", ref.Namespace, "scale", "deployment", ref.Name, "--replicas=0"); err != nil {
			return had, err
		}
		had[ref] = n
		fmt.Fprintf(log, "scaled %s to 0\n", ref)
	}
	return had, nil
}
