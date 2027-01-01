//go:build !linux

package main

import "errors"

func startClatDataplane(_ string, _ *clatKey) (clatDataplane, error) {
	return nil, errors.New("464XLAT/CLAT suportado apenas em Linux (/dev/net/tun)")
}
