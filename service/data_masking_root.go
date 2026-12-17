package service

import (
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var (
	dataMaskingRootMu  sync.RWMutex
	dataMaskingRootKey []byte
)

func InitDataMasking() error {
	rootKey, err := model.LoadOrCreateDataMaskingRoot(common.IsMasterNode)
	if err != nil {
		return err
	}
	copyKey := append([]byte(nil), rootKey...)
	dataMaskingRootMu.Lock()
	dataMaskingRootKey = copyKey
	dataMaskingRootMu.Unlock()
	return nil
}

func getDataMaskingRootKey() ([]byte, error) {
	dataMaskingRootMu.RLock()
	key := dataMaskingRootKey
	dataMaskingRootMu.RUnlock()
	if len(key) == 0 {
		return nil, errors.New("data masking root key is not initialized")
	}
	return append([]byte(nil), key...), nil
}

func SetDataMaskingRootForTest(key []byte) {
	dataMaskingRootMu.Lock()
	if len(key) == 0 {
		dataMaskingRootKey = nil
	} else {
		dataMaskingRootKey = append([]byte(nil), key...)
	}
	dataMaskingRootMu.Unlock()
}
