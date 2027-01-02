package beacon

import (
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func decodeIzarSSZ(body []byte) (*eth.GenericSignedBeaconBlock, error) {
	izarBlock := &eth.SignedBeaconBlockIzar{}
	if err := izarBlock.UnmarshalSSZ(body); err != nil {
		return nil, decodingError(version.String(version.Izar), err)
	}
	return &eth.GenericSignedBeaconBlock{
		Block: &eth.GenericSignedBeaconBlock_Izar{Izar: izarBlock},
	}, nil
}

func decodeIzarJSON(body []byte) (*eth.GenericSignedBeaconBlock, error) {
	return decodeGenericJSON[*structs.SignedBeaconBlockIzar](body, version.String(version.Izar))
}
