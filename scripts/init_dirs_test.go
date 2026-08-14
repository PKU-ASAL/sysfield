package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInitDirsCreatesPrivateDirectories(t *testing.T) {
	root := t.TempDir()
	paths := []string{filepath.Join(root, "artifacts"), filepath.Join(root, "secrets"), filepath.Join(root, "ansible-runs")}
	args := append([]string{"./init-dirs.sh"}, paths...)
	command := exec.Command("sh", args...)
	command.Dir = "."
	require.NoError(t, command.Run())
	for _, path := range paths {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.True(t, info.IsDir())
		require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	}
}

func TestInitDirsRejectsSymlinkWithoutChangingTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "artifacts")
	require.NoError(t, os.Symlink(target, link))

	command := exec.Command("sh", "./init-dirs.sh", link)
	command.Dir = "."
	require.Error(t, command.Run())
	info, err := os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm())
}

func TestInitDirsRejectsExistingNonDirectory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "artifacts")
	require.NoError(t, os.WriteFile(path, []byte("not a directory"), 0o600))
	command := exec.Command("sh", "./init-dirs.sh", path)
	command.Dir = "."
	require.Error(t, command.Run())
}

func TestInitDirsRejectsSymlinkAncestor(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "external")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "data")
	require.NoError(t, os.Symlink(target, link))

	command := exec.Command("sh", "./init-dirs.sh", filepath.Join(link, "artifacts"))
	command.Dir = "."
	require.Error(t, command.Run())
	_, err := os.Stat(filepath.Join(target, "artifacts"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestInitDirsRejectsSymlinkWithTrailingSlash(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "artifacts")
	require.NoError(t, os.Symlink(target, link))

	command := exec.Command("sh", "./init-dirs.sh", link+string(os.PathSeparator))
	command.Dir = "."
	require.Error(t, command.Run())
	info, err := os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm())
}

func TestInitDirsRejectsDotAndParentTraversal(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	require.NoError(t, os.Mkdir(bin, 0o700))
	fakeFind := filepath.Join(bin, "find")
	require.NoError(t, os.WriteFile(fakeFind, []byte("#!/bin/sh\nexit 0\n"), 0o700))
	script, err := filepath.Abs("init-dirs.sh")
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(root, "dir"), 0o700))

	for _, path := range []string{"/tmp/..", "/.", "dir/..", "."} {
		t.Run(path, func(t *testing.T) {
			command := exec.Command("sh", script, path)
			command.Dir = root
			command.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			require.Error(t, command.Run())
		})
	}
}
