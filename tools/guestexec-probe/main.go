package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "guestexec-probe:", err)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: guestexec-probe exec|put")
	}
	switch args[0] {
	case "exec":
		fs := flag.NewFlagSet("exec", flag.ContinueOnError)
		api := fs.String("api", "", "Sysbox API URL")
		token := fs.String("token", "", "bearer token")
		topology := fs.String("topology", "", "topology")
		node := fs.String("node", "", "node")
		timeout := fs.Duration("timeout", 30*time.Second, "timeout")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		argv := fs.Args()
		if *api == "" || *topology == "" || *node == "" || len(argv) == 0 {
			return fmt.Errorf("api, topology, node and command are required")
		}
		got, err := newClient(*api, *token, nil).exec(ctx, *topology, *node, argv, *timeout)
		if err != nil {
			return err
		}
		fmt.Printf("id=%s state=%s exit_code=%d\n", got.ID, got.Status, got.Result.ExitCode)
		os.Stdout.Write(got.stdout())
		os.Stderr.Write(got.stderr())
		return nil
	case "put":
		fs := flag.NewFlagSet("put", flag.ContinueOnError)
		api := fs.String("api", "", "Sysbox API URL")
		token := fs.String("token", "", "bearer token")
		topology := fs.String("topology", "", "topology")
		node := fs.String("node", "", "node")
		src := fs.String("src", "", "source")
		dst := fs.String("dst", "", "destination")
		mode := fs.String("mode", "0600", "mode")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *api == "" || *topology == "" || *node == "" || *src == "" || *dst == "" {
			return fmt.Errorf("api, topology, node, src and dst are required")
		}
		got, err := newClient(*api, *token, nil).put(ctx, *topology, *node, *src, *dst, *mode)
		if err != nil {
			return err
		}
		fmt.Printf("id=%s state=%s\n", got.ID, got.Status)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
