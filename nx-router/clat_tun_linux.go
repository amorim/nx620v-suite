//go:build linux

package main

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	clatIoctlSetIFF     = 0x400454ca
	clatIoctlSetOffload = 0x400454d0
	clatIffTun          = 0x0001
	clatIffMultiQueue   = 0x0100
	clatIffNoPI         = 0x1000
	clatIffVnetHdr      = 0x4000
	clatTunFCsum        = 0x01
	clatTunFTSO4        = 0x02
	clatTunFTSO6        = 0x04
)

type clatIfreq struct {
	Name  [16]byte
	Flags uint16
	Pad   [22]byte
}

type linuxClatDataplane struct {
	name      string
	files     []*os.File
	vnet      bool
	keyPtr    atomic.Pointer[clatKey]
	rxPackets atomic.Uint64
	txPackets atomic.Uint64
	rxBytes   atomic.Uint64
	txBytes   atomic.Uint64
	dropped   atomic.Uint64
	closing   atomic.Bool
	stopOnce  sync.Once
	wg        sync.WaitGroup
}

// openClatTunQueue segue a ordem obrigatoria do netpoller Go:
// syscall.Open -> TUNSETIFF -> TUNSETOFFLOAD -> SetNonblock(true) -> os.NewFile.
// Abrir via os.OpenFile antes do TUNSETIFF registra um fd nao vinculado no epoll e quebra filas.
func openClatTunQueue(name string, flags uint16, offload uintptr) (*os.File, error) {
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var req clatIfreq
	copy(req.Name[:], name)
	req.Flags = flags
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), clatIoctlSetIFF, uintptr(unsafe.Pointer(&req))); errno != 0 {
		_ = syscall.Close(fd)
		return nil, errno
	}
	if offload != 0 {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), clatIoctlSetOffload, offload); errno != 0 {
			_ = syscall.Close(fd)
			return nil, fmt.Errorf("TUNSETOFFLOAD: %v", errno)
		}
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return nil, fmt.Errorf("SetNonblock: %v", err)
	}
	return os.NewFile(uintptr(fd), "/dev/net/tun"), nil
}

func startClatDataplane(name string, initialKey *clatKey) (clatDataplane, error) {
	wantQ := runtime.NumCPU()
	if wantQ < 1 {
		wantQ = 1
	}
	if wantQ > 4 {
		wantQ = 4
	}

	type modeSpec struct {
		flags   uint16
		offload uintptr
		vnet    bool
		queues  int
	}
	specs := []modeSpec{
		{clatIffTun | clatIffNoPI | clatIffMultiQueue | clatIffVnetHdr, clatTunFCsum | clatTunFTSO4 | clatTunFTSO6, true, wantQ},
		{clatIffTun | clatIffNoPI | clatIffVnetHdr, clatTunFCsum | clatTunFTSO4 | clatTunFTSO6, true, 1},
		{clatIffTun | clatIffNoPI | clatIffMultiQueue, 0, false, wantQ},
		{clatIffTun | clatIffNoPI, 0, false, 1},
	}

	var files []*os.File
	var chosen modeSpec
	var lastErr error
	for _, sp := range specs {
		var opened []*os.File
		ok := true
		for i := 0; i < sp.queues; i++ {
			f, err := openClatTunQueue(name, sp.flags, sp.offload)
			if err != nil {
				lastErr = err
				ok = false
				break
			}
			opened = append(opened, f)
		}
		if ok {
			files = opened
			chosen = sp
			break
		}
		for _, f := range opened {
			_ = f.Close()
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("abrir TUN %s: %v", name, lastErr)
	}

	dp := &linuxClatDataplane{
		name:  name,
		files: files,
		vnet:  chosen.vnet,
	}
	dp.keyPtr.Store(initialKey)

	for i, f := range files {
		dp.wg.Add(1)
		go dp.worker(i, f)
	}
	return dp, nil
}

func (d *linuxClatDataplane) worker(idx int, f *os.File) {
	defer d.wg.Done()
	// Buffer pre-alocado por worker com 24 bytes de headroom para expansao IPv4->IPv6 zero-copy.
	const readOff = 24
	buf := make([]byte, readOff+vnetHdrSize+65535+64)
	vnet := d.vnet
	hdrOff := 0
	if vnet {
		hdrOff = vnetHdrSize
	}
	for {
		n, err := f.Read(buf[readOff:])
		if err != nil {
			if !d.closing.Load() {
				log.Printf("clat: worker %d encerrado: %v", idx, err)
			}
			return
		}
		k := d.keyPtr.Load()
		if k == nil || n <= hdrOff {
			continue
		}
		ver := buf[readOff+hdrOff] >> 4
		out := k.translatePacket(buf, readOff, n, vnet)
		if out == nil {
			d.dropped.Add(1)
			continue
		}
		if _, werr := f.Write(out); werr != nil {
			d.dropped.Add(1)
			continue
		}
		payBytes := uint64(len(out) - hdrOff)
		if ver == 4 {
			d.txPackets.Add(1)
			d.txBytes.Add(payBytes)
		} else {
			d.rxPackets.Add(1)
			d.rxBytes.Add(payBytes)
		}
	}
}

func (d *linuxClatDataplane) UpdateKey(k *clatKey) {
	d.keyPtr.Store(k)
}

func (d *linuxClatDataplane) Stats() clatDataplaneStats {
	return clatDataplaneStats{
		Queues:    len(d.files),
		VnetHdr:   d.vnet,
		RxPackets: d.rxPackets.Load(),
		TxPackets: d.txPackets.Load(),
		RxBytes:   d.rxBytes.Load(),
		TxBytes:   d.txBytes.Load(),
		Dropped:   d.dropped.Load(),
	}
}

func (d *linuxClatDataplane) Close() {
	d.stopOnce.Do(func() {
		d.closing.Store(true)
		for _, f := range d.files {
			_ = f.Close()
		}
		d.wg.Wait()
	})
}
