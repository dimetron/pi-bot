// Command substrate-workspaces prepares Substrate for PiBot workspaces
// (spec 118 §9.7): the atespace "pibot" and its access policy, which makes the
// workspace service (agent-computer-proxy's ServiceAccount) an owner of that
// atespace only. It is run once by an operator holding a global-owner
// credential (on k3s, a token for ate-system/ate-client). Dry run by default.
//
//	go run ./scripts/substrate-workspaces -addr 127.0.0.1:18443 -ca ca.pem -token-file t [-apply]
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	ateapi "go.ate.dev/substrate/api/ateapi/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

func main() {
	addr := flag.String("addr", "api.ate-system.svc:443", "ate-api-server address")
	caFile := flag.String("ca", "", "servicedns trust bundle (PEM)")
	tokenFile := flag.String("token-file", "", "global-owner token (audience api.ate-system.svc)")
	atespace := flag.String("atespace", "pibot", "atespace for workspaces")
	member := flag.String("owner", "user:system:serviceaccount:kagent:agent-computer-proxy", "principal made owner of the atespace")
	apply := flag.Bool("apply", false, "make the changes (default: print them)")
	flag.Parse()
	if err := run(*addr, *caFile, *tokenFile, *atespace, *member, *apply); err != nil {
		fmt.Fprintln(os.Stderr, "substrate-workspaces:", err)
		os.Exit(1)
	}
}

func run(addr, caFile, tokenFile, atespace, member string, apply bool) error {
	if caFile == "" || tokenFile == "" {
		return errors.New("-ca and -token-file are required")
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return fmt.Errorf("no certificates in %s", caFile)
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: "api.ate-system.svc", MinVersion: tls.VersionTLS12})),
		grpc.WithAuthority("api.ate-system.svc"),
		grpc.WithPerRPCCredentials(bearer(strings.TrimSpace(string(token)))))
	if err != nil {
		return err
	}
	defer conn.Close()
	c := ateapi.NewControlClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ref := &ateapi.ObjectRef{Name: atespace}

	switch _, err := c.GetAtespace(ctx, &ateapi.GetAtespaceRequest{Atespace: ref}); {
	case status.Code(err) == codes.NotFound:
		fmt.Printf("+ atespace %s\n", atespace)
		if apply {
			if _, err := c.CreateAtespace(ctx, &ateapi.CreateAtespaceRequest{Atespace: &ateapi.Atespace{Metadata: &ateapi.ResourceMetadata{Name: atespace}}}); err != nil {
				return fmt.Errorf("create atespace: %w", err)
			}
		}
	case err != nil:
		return fmt.Errorf("get atespace: %w", err)
	default:
		fmt.Printf("= atespace %s exists\n", atespace)
	}

	policy, err := c.GetAtespaceAccessPolicy(ctx, &ateapi.GetAtespaceAccessPolicyRequest{Atespace: ref, Name: "default"})
	switch {
	case status.Code(err) == codes.NotFound: // also before -apply created the atespace
		fmt.Printf("+ access policy %s/default: owner = [%s]\n", atespace, member)
		if apply {
			_, err := c.CreateAtespaceAccessPolicy(ctx, &ateapi.CreateAtespaceAccessPolicyRequest{Atespace: ref, AccessPolicy: &ateapi.AccessPolicy{
				Metadata: &ateapi.ResourceMetadata{Name: "default"},
				Bindings: []*ateapi.Binding{{Role: "owner", Members: []string{member}}},
			}})
			if err != nil {
				return fmt.Errorf("create access policy: %w", err)
			}
		}
	case err != nil:
		return fmt.Errorf("get access policy: %w", err)
	default:
		for _, b := range policy.GetBindings() {
			if b.GetRole() == "owner" && slices.Contains(b.GetMembers(), member) {
				fmt.Printf("= access policy %s/default already makes %s owner\n", atespace, member)
				return nil
			}
		}
		fmt.Printf("~ access policy %s/default: add %s to owner\n", atespace, member)
		if apply {
			added := false
			for _, b := range policy.GetBindings() {
				if b.GetRole() == "owner" {
					b.Members, added = append(b.Members, member), true
				}
			}
			if !added {
				policy.Bindings = append(policy.Bindings, &ateapi.Binding{Role: "owner", Members: []string{member}})
			}
			policy.Metadata.Atespace = "" // must be empty on an atespace-scoped policy
			if _, err := c.UpdateAtespaceAccessPolicy(ctx, &ateapi.UpdateAtespaceAccessPolicyRequest{Atespace: ref, AccessPolicy: policy}); err != nil {
				return fmt.Errorf("update access policy: %w", err)
			}
		}
	}
	if !apply {
		fmt.Println("(dry run; -apply makes these changes)")
	}
	return nil
}

type bearer string

func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}

func (bearer) RequireTransportSecurity() bool { return true }
