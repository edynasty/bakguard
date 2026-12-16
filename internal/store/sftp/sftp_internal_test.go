package sftpstore

import (
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/pkg/sftp"
)

func newPipeSFTPClient(t *testing.T) *sftp.Client {
	t.Helper()
	cConn, sConn := net.Pipe()
	srv, err := sftp.NewServer(sConn, sftp.WithServerWorkingDirectory(t.TempDir()))
	if err != nil {
		_ = cConn.Close()
		_ = sConn.Close()
		t.Fatalf("sftp.NewServer: %v", err)
	}
	go func() {
		_ = srv.Serve()
		_ = srv.Close()
	}()
	t.Cleanup(func() {
		_ = cConn.Close()
		_ = sConn.Close()
	})

	client, err := sftp.NewClientPipe(cConn, cConn)
	if err != nil {
		t.Fatalf("sftp.NewClientPipe: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestMaybeResetConnectionErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{
			name: "wrapped ErrSSHFxConnectionLost with ErrUnexpectedEOF",
			err:  fmt.Errorf("%w: %w", sftp.ErrSSHFxConnectionLost, io.ErrUnexpectedEOF),
		},
		{
			name: "wrapped ErrSSHFxConnectionLost bare",
			err:  fmt.Errorf("session dropped: %w", sftp.ErrSSHFxConnectionLost),
		},
		{
			name: "wrapped ErrSSHFxNoConnection",
			err:  fmt.Errorf("no conn: %w", sftp.ErrSSHFxNoConnection),
		},
		{
			name: "ErrUnexpectedEOF",
			err:  io.ErrUnexpectedEOF,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newPipeSFTPClient(t)
			st := &Store{sftpClient: client}
			st.maybeReset(client, tc.err)
			if st.sftpClient != nil {
				t.Fatalf("maybeReset(%v) left sftpClient non-nil, want reset to nil", tc.err)
			}
		})
	}
}
