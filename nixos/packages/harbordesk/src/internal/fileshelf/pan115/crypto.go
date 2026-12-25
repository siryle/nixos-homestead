package pan115

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/big"
)

var (
	rsaKey       = []byte{0x8d, 0xa5, 0xa5, 0x8d}
	rsaMod, _    = new(big.Int).SetString("8686980c0f5a24c4b9d43020cd2c22703ff3f450756529058b1cf88f09b8602136477198a6e2683149659bd122c33592fdb5ad47944ad1ea4d36c6b172aad6338c3bb6ac6227502d010993ac967d1aef00f0c8e038de2e4d3bc2ec368af2e9f10a6f1eda4f7262f136420c07c331b871bf139f74f3010e3c4fe57df3afb71683", 16)
	rsaExponent  = big.NewInt(0x10001)
	rsaKeyL      = []byte{0x78, 0x06, 0xad, 0x4c, 0x33, 0x86, 0x5d, 0x18, 0x4c, 0x01, 0x3f, 0x46}
	rsaKeyStream = []byte{
		0xf0, 0xe5, 0x69, 0xae, 0xbf, 0xdc, 0xbf, 0x8a, 0x1a, 0x45, 0xe8, 0xbe, 0x7d, 0xa6, 0x73, 0xb8,
		0xde, 0x8f, 0xe7, 0xc4, 0x45, 0xda, 0x86, 0xc4, 0x9b, 0x64, 0x8b, 0x14, 0x6a, 0xb4, 0xf1, 0xaa,
		0x38, 0x01, 0x35, 0x9e, 0x26, 0x69, 0x2c, 0x86, 0x00, 0x6b, 0x4f, 0xa5, 0x36, 0x34, 0x62, 0xa6,
		0x2a, 0x96, 0x68, 0x18, 0xf2, 0x4a, 0xfd, 0xbd, 0x6b, 0x97, 0x8f, 0x4d, 0x8f, 0x89, 0x13, 0xb7,
		0x6c, 0x8e, 0x93, 0xed, 0x0e, 0x0d, 0x48, 0x3e, 0xd7, 0x2f, 0x88, 0xd8, 0xfe, 0xfe, 0x7e, 0x86,
		0x50, 0x95, 0x4f, 0xd1, 0xeb, 0x83, 0x26, 0x34, 0xdb, 0x66, 0x7b, 0x9c, 0x7e, 0x9d, 0x7a, 0x81,
		0x32, 0xea, 0xb6, 0x33, 0xde, 0x3a, 0xa9, 0x59, 0x34, 0x66, 0x3b, 0xaa, 0xba, 0x81, 0x60, 0x48,
		0xb9, 0xd5, 0x81, 0x9c, 0xf8, 0x6c, 0x84, 0x77, 0xff, 0x54, 0x78, 0x26, 0x5f, 0xbe, 0xe8, 0x1e,
		0x36, 0x9f, 0x34, 0x80, 0x5c, 0x45, 0x2c, 0x9b, 0x76, 0xd5, 0x1b, 0x8f, 0xcc, 0xc3, 0xb8, 0xf5,
	}
)

func rsaEncrypt115(payload []byte) string {
	first := xorBytes(payload, rsaKey)
	for left, right := 0, len(first)-1; left < right; left, right = left+1, right-1 {
		first[left], first[right] = first[right], first[left]
	}
	message := append(make([]byte, 16), xorBytes(first, rsaKeyL)...)
	var encrypted bytes.Buffer
	for offset := 0; offset < len(message); offset += 117 {
		end := offset + 117
		if end > len(message) {
			end = len(message)
		}
		block := make([]byte, 128)
		block[0] = 0
		block[1] = 2
		for index := 2; index < 2+(128-3-(end-offset)); index++ {
			block[index] = 2
		}
		block[127-(end-offset)] = 0
		copy(block[128-(end-offset):], message[offset:end])
		value := new(big.Int).Exp(new(big.Int).SetBytes(block), rsaExponent, rsaMod)
		encoded := value.Bytes()
		if len(encoded) < 128 {
			encrypted.Write(make([]byte, 128-len(encoded)))
		}
		encrypted.Write(encoded)
	}
	return base64.StdEncoding.EncodeToString(encrypted.Bytes())
}

func rsaDecrypt115(encoded string) ([]byte, error) {
	ciphertext, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%128 != 0 {
		return nil, fmt.Errorf("invalid 115 RSA response length")
	}
	var message []byte
	for offset := 0; offset < len(ciphertext); offset += 128 {
		value := new(big.Int).Exp(new(big.Int).SetBytes(ciphertext[offset:offset+128]), rsaExponent, rsaMod)
		block := value.Bytes()
		if len(block) < 128 {
			block = append(make([]byte, 128-len(block)), block...)
		}
		separator := bytes.IndexByte(block[2:], 0)
		if separator < 0 {
			return nil, fmt.Errorf("invalid 115 RSA padding")
		}
		message = append(message, block[2+separator+1:]...)
	}
	if len(message) < 16 {
		return nil, fmt.Errorf("invalid 115 RSA payload")
	}
	randKey := message[:16]
	keyStream := rsaGeneratedKey(randKey, 12)
	data := xorBytes(message[16:], keyStream)
	for left, right := 0, len(data)-1; left < right; left, right = left+1, right-1 {
		data[left], data[right] = data[right], data[left]
	}
	return xorBytes(data, rsaKey), nil
}

func rsaGeneratedKey(randKey []byte, size int) []byte {
	key := make([]byte, size)
	length := size * (size - 1)
	index := 0
	for i := range key {
		key[i] = rsaKeyStream[length] ^ (randKey[i] + rsaKeyStream[index])
		length -= size
		index += size
	}
	return key
}

func xorBytes(value, key []byte) []byte {
	result := make([]byte, len(value))
	first := len(value) & 3
	for index := 0; index < first; index++ {
		result[index] = value[index] ^ key[index]
	}
	for index := first; index < len(value); index++ {
		result[index] = value[index] ^ key[(index-first)%len(key)]
	}
	return result
}
