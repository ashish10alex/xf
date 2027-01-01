package toolpath

import (
	"context"

	"golang.org/x/sys/windows/registry"
)

// userPath is the PATH a program started from the desktop gets now: the
// computer's folders, then the user's, which installers write to the
// registry.
func userPath(context.Context) (string, error) {
	machine, err := regPath(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	user, userErr := regPath(registry.CURRENT_USER, `Environment`)
	if err != nil && userErr != nil {
		return "", err
	}
	return machine + ";" + user, nil
}

func regPath(root registry.Key, key string) (string, error) {
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer func() { _ = k.Close() }()
	v, _, err := k.GetStringValue("Path")
	if err != nil {
		return "", err
	}
	return registry.ExpandString(v)
}
