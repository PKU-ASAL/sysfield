package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

var bridge = flag.Bool("bridge", false, "forward a private service socket")
var listenNetwork = flag.String("listen-network", "unix", "unix or tcp")
var listenAddress = flag.String("listen", "", "listener address")
var targetNetwork = flag.String("target-network", "tcp", "unix or tcp")
var targetAddress = flag.String("target", "", "upstream address")
var allowedPeer = flag.String("allow-ip", "", "required TCP peer address")

func runBridge() {
	if *listenNetwork == "unix" {
		_ = os.Remove(*listenAddress)
	}
	listener, err := net.Listen(*listenNetwork, *listenAddress)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer listener.Close()
	if *listenNetwork == "unix" {
		if err := os.Chmod(*listenAddress, 0600); err != nil {
			panic(err)
		}
	}
	fmt.Println("private socket bridge ready:", *listenNetwork, *listenAddress)
	for {
		client, err := listener.Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if *listenNetwork == "tcp" {
			peer, _, _ := net.SplitHostPort(client.RemoteAddr().String())
			if *allowedPeer == "" || peer != *allowedPeer {
				client.Close()
				continue
			}
		}
		go func() {
			defer client.Close()
			upstream, err := net.DialTimeout(*targetNetwork, *targetAddress, 3*time.Second)
			if err != nil {
				return
			}
			defer upstream.Close()
			client.SetDeadline(time.Now().Add(60 * time.Second))
			upstream.SetDeadline(time.Now().Add(60 * time.Second))
			go io.Copy(upstream, client)
			io.Copy(client, upstream)
		}()
	}
}
