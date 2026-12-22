package krb5_test

import (
	"context"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/internal/livetest"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/sasl/krb5"
	"recursiveai.org/go/onemail/smtp"
)

// TestLive signs in to real mail servers with tickets from a real KDC. Beyond
// the variables package livetest describes, it takes:
//
//	ONEMAIL_TEST_KDC            address of the KDC
//	ONEMAIL_TEST_KRB5_REALM     its realm
//	ONEMAIL_TEST_KRB5_USER      the principal that signs in (default the user)
//	ONEMAIL_TEST_KRB5_DIR       directory with its keytab, named "keytab", and
//	                            one credential cache per encryption type, named
//	                            "ccache." and the type as in krb5.conf
func TestLive(t *testing.T) {
	kdc := livetest.Env("KDC", "")
	if kdc == "" {
		t.Skip("ONEMAIL_TEST_KDC is not set")
	}
	realm, dir := livetest.Env("KRB5_REALM", ""), livetest.Env("KRB5_DIR", "")
	principal := livetest.Env("KRB5_USER", livetest.User())
	for name, enctype := range map[string]krb5.EncryptionType{
		"aes128-sha1": krb5.AES128SHA1, "aes256-sha1": krb5.AES256SHA1,
		"aes128-sha2": krb5.AES128SHA256, "aes256-sha2": krb5.AES256SHA384,
	} {
		config, err := krb5.ParseConfig([]byte("[libdefaults]\n default_realm = " + realm +
			"\n default_tkt_enctypes = " + name + "\n permitted_enctypes = " + name + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		options := []krb5.Option{krb5.WithConfig(config), krb5.WithKDC(realm, kdc)}
		t.Run(name+"/keytab", func(t *testing.T) {
			keytab, err := krb5.LoadKeytab(filepath.Join(dir, "keytab"))
			if err != nil {
				t.Fatal(err)
			}
			client, err := krb5.NewWithKeytab(principal, keytab, options...)
			if err != nil {
				t.Fatal(err)
			}
			signIn(t, client, enctype)
		})
		t.Run(name+"/ccache", func(t *testing.T) {
			cache, err := krb5.LoadCCache(filepath.Join(dir, "ccache."+name))
			if err != nil {
				t.Fatal(err)
			}
			client, err := krb5.NewFromCCache(cache, options...)
			if err != nil {
				t.Fatal(err)
			}
			signIn(t, client, enctype)
		})
	}
}

// signIn authenticates to each mail service with each GSS mechanism the server
// offers, over STARTTLS and implicit TLS.
func signIn(t *testing.T, client *krb5.Client, enctype krb5.EncryptionType) {
	for _, mechanism := range []struct {
		name string
		make func(sasl.GSSSource, string, string) sasl.Mechanism
	}{
		{"GSSAPI", func(s sasl.GSSSource, service, host string) sasl.Mechanism { return sasl.GSSAPI(s, service, host, "") }},
		{"GSS-SPNEGO", sasl.GSSSPNEGO},
	} {
		for _, env := range []string{"SMTP", "SMTPS", "IMAP", "IMAPS", "POP3", "POP3S"} {
			t.Run(mechanism.name+"/"+env, func(t *testing.T) {
				address, dial := livetest.Server(t, env)
				ctx := livetest.Context(t)
				host := livetest.ServerName()
				use := func(service string, offered []string) sasl.Mechanism {
					for _, o := range offered {
						if o == mechanism.name {
							return mechanism.make(client, service, host)
						}
					}
					t.Skipf("not offered: %s (server offers %v)", mechanism.name, offered)
					return nil
				}
				switch env {
				case "SMTP", "SMTPS":
					security := smtp.StartTLS
					if env == "SMTPS" {
						security = smtp.TLS
					}
					c, err := smtp.Dial(ctx, address, smtp.WithSecurity(security), smtp.WithDialer(dial), smtp.WithTLSConfig(livetest.TLS(t)))
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					if _, err := c.Conn().Authenticate(ctx, use("smtp", c.Capabilities().Mechanisms())); err != nil {
						t.Fatal(err)
					}
					id := livetest.ID()
					if _, err := c.Send(ctx, smtp.FromBytes(livetest.Message(id))); err != nil {
						t.Fatalf("send: %v", err)
					}
				case "IMAP", "IMAPS":
					mode := imap.WithSecurity(imap.StartTLS)
					if env == "IMAPS" {
						mode = imap.WithSecurity(imap.TLS)
					}
					c, err := imap.Dial(ctx, address, mode, imap.WithDialer(dial), imap.WithTLSConfig(livetest.TLS(t)))
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					if err := c.Authenticate(ctx, use("imap", c.Mechanisms())); err != nil {
						t.Fatal(err)
					}
					if _, err := c.Select(ctx, "INBOX"); err != nil {
						t.Errorf("after auth: %v", err)
					}
				default:
					security := pop3.StartTLS
					if env == "POP3S" {
						security = pop3.TLS
					}
					c, err := pop3.Dial(ctx, address, pop3.WithSecurity(security), pop3.WithDialer(dial), pop3.WithTLSConfig(livetest.TLS(t)))
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					if err := c.Authenticate(ctx, use("pop", c.Capabilities().Mechanisms())); err != nil {
						t.Fatal(err)
					}
					if _, _, err := c.Stat(ctx); err != nil {
						t.Errorf("after auth: %v", err)
					}
				}
				key, err := client.Ticket(context.WithoutCancel(ctx), servicePrincipal(env, host))
				if err != nil || key.Key.Type != enctype {
					t.Errorf("the session key has type %d, want %d (%v)", key.Key.Type, enctype, err)
				}
			})
		}
	}
}

func servicePrincipal(env, host string) krb5.Principal {
	service := map[string]string{"SMTP": "smtp", "SMTPS": "smtp", "IMAP": "imap", "IMAPS": "imap"}[env]
	if service == "" {
		service = "pop"
	}
	return krb5.Principal{Components: []string{service, host}}
}
