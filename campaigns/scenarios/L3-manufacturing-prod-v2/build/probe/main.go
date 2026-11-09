package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func main() {
	tcp := flag.Bool("tcp", false, "TCP connect")
	header := flag.String("header", "", "extra HTTP header")
	host := flag.String("host", "", "Host override")
	contains := flag.String("contains", "", "required body marker")
	budget := flag.Duration("wait", 300*time.Second, "readiness deadline")
	flag.Parse()
	if *bridge {
		runBridge()
		return
	}
	if flag.NArg() != 1 {
		os.Exit(2)
	}
	target := flag.Arg(0)
	address := target
	request := ""
	if !*tcp {
		u, e := url.Parse(target)
		if e != nil || u.Scheme != "http" {
			os.Exit(2)
		}
		address = u.Host
		if u.Port() == "" {
			address = net.JoinHostPort(u.Hostname(), "80")
		}
		hh := u.Host
		if *host != "" {
			hh = *host
		}
		request = "GET " + u.RequestURI() + " HTTP/1.0\r\nHost: " + hh + "\r\n" + *header + "\r\nConnection: close\r\n\r\n"
	}
	deadline := time.Now().Add(*budget)
	var err error
	for {
		var c net.Conn
		c, err = net.DialTimeout("tcp4", address, 3*time.Second)
		if err == nil {
			c.SetDeadline(time.Now().Add(5 * time.Second))
			if *tcp {
				c.Close()
				fmt.Println("TCP ready:", target)
				return
			}
			_, err = c.Write([]byte(request))
			if err == nil {
				var r *http.Response
				r, err = http.ReadResponse(bufio.NewReader(c), nil)
				if err == nil {
					var b []byte
					b, err = io.ReadAll(io.LimitReader(r.Body, 2<<20))
					r.Body.Close()
					body := string(b)
					if err == nil && r.StatusCode >= 200 && r.StatusCode < 400 && !strings.Contains(body, "Fatal error") && !strings.Contains(body, "PLACEHOLDER") && strings.Contains(body, *contains) {
						c.Close()
						fmt.Println("HTTP ready:", target, r.StatusCode)
						return
					}
					err = fmt.Errorf("HTTP %d or invalid business body", r.StatusCode)
				}
			}
			c.Close()
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(os.Stderr, "not ready:", target, err)
			os.Exit(1)
		}
		time.Sleep(2 * time.Second)
	}
}
