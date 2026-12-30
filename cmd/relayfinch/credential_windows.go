package main

import "golang.org/x/sys/windows/registry"

func persistentCredential(source string) (string, error) {
	hive, path := registry.CURRENT_USER, "Environment"
	if source == "machine" {
		hive, path = registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	}
	k, err := registry.OpenKey(hive, path, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer k.Close()
	value, _, err := k.GetStringValue(key)
	if err == registry.ErrNotExist {
		return "", nil
	}
	return value, err
}
