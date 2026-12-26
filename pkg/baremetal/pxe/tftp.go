// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pxe

import (
	"bytes"
	"fmt"
	"io"
	"io/ioutil"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/baremetal/options"
	"yunion.io/x/onecloud/pkg/util/tftp"
)

var (
	PxeLinuxCfgPattern = `^pxelinux.cfg/01-(?P<mac>([0-9a-f]{2}-){5}[0-9a-f]{2})$`
	GrubCfgPattern     = `grub/grub.cfg-01-(?P<mac>([0-9a-f]{2}-){5}[0-9a-f]{2})$`
)

type TFTPHandler struct {
	RootDir          string
	BaremetalManager IBaremetalManager
}

func NewTFTPHandler(rootDir string, baremetalManager IBaremetalManager) (*TFTPHandler, error) {
	resolvedRoot, err := canonicalizeTFTPRoot(rootDir)
	if err != nil {
		return nil, err
	}
	return &TFTPHandler{
		RootDir:          resolvedRoot,
		BaremetalManager: baremetalManager,
	}, nil
}

func canonicalizeTFTPRoot(rootDir string) (string, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("TFTP root dir %q abs error: %v", rootDir, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("TFTP root dir %q resolve error: %v", rootDir, err)
	}
	st, err := os.Stat(resolvedRoot)
	if err != nil {
		return "", fmt.Errorf("TFTP root dir %q  stat error: %v", rootDir, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("TFTP root dir %q is not a directory", rootDir)
	}
	return resolvedRoot, nil
}

// Handle is called when client starts file download from server
func (h *TFTPHandler) Handle(filename string, clientAddr net.Addr) (io.ReadCloser, int64, error) {
	regPxeEx := regexp.MustCompile(PxeLinuxCfgPattern)
	pxeMatches := regPxeEx.FindStringSubmatch(filename)

	regGrubEx := regexp.MustCompile(GrubCfgPattern)
	grubMatches := regGrubEx.FindStringSubmatch(filename)

	if len(pxeMatches) != 0 || len(grubMatches) != 0 {
		paramsMap := make(map[string]string)
		// pxelinux config matched
		for i, name := range regPxeEx.SubexpNames() {
			if i > 0 && i <= len(pxeMatches) {
				paramsMap[name] = pxeMatches[i]
			}
		}
		// grub config matched
		for i, name := range regGrubEx.SubexpNames() {
			if i > 0 && i <= len(grubMatches) {
				paramsMap[name] = grubMatches[i]
			}
		}
		mac, ok := paramsMap["mac"]
		if !ok {
			return nil, 0, fmt.Errorf("request filename %q not found mac pattern", filename)
		}
		macAddr, err := net.ParseMAC(mac)
		if err != nil {
			return nil, 0, fmt.Errorf("Parse mac string %q error: %v", mac, err)
		}
		return h.sendPxeLinuxCfgResponse(macAddr, clientAddr)
	}
	return h.sendFile(filename, clientAddr)
}

func (h *TFTPHandler) sendPxeLinuxCfgResponse(mac net.HardwareAddr, _ net.Addr) (io.ReadCloser, int64, error) {
	log.Debugf("[TFTP] client mac: %s", mac)
	bmInstance := h.BaremetalManager.GetBaremetalByMac(mac)
	if bmInstance == nil {
		err := fmt.Errorf("Not found baremetal instance by mac: %s", mac)
		log.Errorf("Get baremetal error: %v", err)
		return nil, 0, err
	}
	respStr := bmInstance.GetTFTPResponse()
	log.Debugf("[TFTP] get tftp response config: %s", respStr)
	bs := []byte(respStr)
	size := int64(len(bs))
	buffer := bytes.NewBufferString(respStr)

	return ioutil.NopCloser(buffer), size, nil
}

func (h *TFTPHandler) sendFile(filename string, _ net.Addr) (io.ReadCloser, int64, error) {
	if mapped, ok := options.Options.TftpFileMap[filename]; ok {
		return openRegularFile(mapped)
	}
	return h.openRootFile(filename)
}

func openRegularFile(filename string) (io.ReadCloser, int64, error) {
	st, err := os.Stat(filename)
	if err != nil {
		log.Errorf("TFTP stat file %q error: %v", filename, err)
		return nil, 0, err
	}
	if !st.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("requested path %q is not a file", filename)
	}

	file, err := os.Open(filename)
	if err != nil {
		log.Errorf("TFTP open file %q error: %v", filename, err)
		return nil, 0, err
	}
	return file, st.Size(), nil
}

func (h *TFTPHandler) openRootFile(filename string) (io.ReadCloser, int64, error) {
	rel, err := sanitizeTFTPRelPath(filename)
	if err != nil {
		log.Errorf("TFTP reject file %q: %v", filename, err)
		return nil, 0, err
	}

	resolved, err := resolveTFTPFile(h.RootDir, rel)
	if err != nil {
		log.Errorf("TFTP resolve file %q error: %v", filename, err)
		return nil, 0, err
	}

	root, err := os.OpenRoot(h.RootDir)
	if err != nil {
		log.Errorf("TFTP open root %q error: %v", h.RootDir, err)
		return nil, 0, err
	}
	defer root.Close()

	file, err := root.Open(rel)
	if err != nil {
		log.Errorf("TFTP open file %q error: %v", resolved, err)
		return nil, 0, err
	}
	st, err := file.Stat()
	if err != nil {
		file.Close()
		log.Errorf("TFTP stat file %q error: %v", resolved, err)
		return nil, 0, err
	}
	if !st.Mode().IsRegular() {
		file.Close()
		return nil, 0, fmt.Errorf("requested path %q is not a file", filename)
	}
	return file, st.Size(), nil
}

// sanitizeTFTPRelPath converts an RRQ filename into a relative path under the
// TFTP root. Parent-directory segments are rejected. A leading slash is treated
// as relative to the root so PXE clients that request "/pxelinux.0" still work.
func sanitizeTFTPRelPath(fileName string) (string, error) {
	if fileName == "" {
		return "", fmt.Errorf("empty tftp filename")
	}
	if strings.ContainsRune(fileName, 0) {
		return "", fmt.Errorf("tftp filename contains NUL")
	}
	slashName := filepath.ToSlash(fileName)
	for strings.HasPrefix(slashName, "/") {
		slashName = strings.TrimPrefix(slashName, "/")
	}
	if slashName == "" {
		return "", fmt.Errorf("invalid tftp filename %q", fileName)
	}
	for _, seg := range strings.Split(slashName, "/") {
		if seg == ".." {
			return "", fmt.Errorf("tftp filename %q contains parent directory", fileName)
		}
	}
	clean := path.Clean(slashName)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", fmt.Errorf("invalid tftp filename %q", fileName)
	}
	return filepath.FromSlash(clean), nil
}

func resolveTFTPFile(rootDir, rel string) (string, error) {
	joined := filepath.Join(rootDir, rel)
	absJoined, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("abs tftp path %q: %v", rel, err)
	}
	if !pathInsideRoot(rootDir, absJoined) {
		return "", fmt.Errorf("tftp path %q escapes root", rel)
	}
	resolved, err := filepath.EvalSymlinks(absJoined)
	if err != nil {
		return "", err
	}
	if !pathInsideRoot(rootDir, resolved) {
		return "", fmt.Errorf("tftp path %q escapes root", rel)
	}
	return resolved, nil
}

func pathInsideRoot(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+string(filepath.Separator))
}

func (h *TFTPHandler) transferLog(clientAddr net.Addr, path string, err error) {
	log.Debugf("TFTP transfer log clientAddr: %s, path: %s, error: %v", clientAddr, path, err)
}

func (s *Server) serveTFTP(l net.PacketConn, handler *TFTPHandler) error {
	bindDial := func(network, addr string) (net.Conn, error) {
		localIp := l.LocalAddr().(*net.UDPAddr).IP
		remoteAddr, err := net.ResolveUDPAddr("udp", addr)
		if err != nil {
			return nil, err
		}
		log.Debugf("[TFTP] dial udp localAddr %s, remoteAddr: %s", localIp, remoteAddr.String())
		return net.DialUDP("udp", &net.UDPAddr{
			IP:   localIp,
			Port: 0, // random free port
		}, remoteAddr)
	}

	ts := tftp.Server{
		Handler:     handler.Handle,
		InfoLog:     func(msg string) { log.Debugf("TFTP msg: %s", msg) },
		TransferLog: handler.transferLog,
		Dial:        bindDial,

		MaxBlockSize:  int64(options.Options.TftpBlockSizeInBytes),
		WriteAttempts: options.Options.TftpMaxTimeoutRetries,
	}
	err := ts.Serve(l)
	if err != nil {
		return fmt.Errorf("TFTP server shut down: %v", err)
	}
	return nil
}
