package params

// HoleskyConfig defines the config for the Holesky beacon chain testnet.
func HoleskyConfig() *BeaconChainConfig {
	cfg := MainnetConfig()
	cfg.MinGenesisTime = 1695902100
	cfg.GenesisDelay = 300
	cfg.ConfigName = HoleskyName
	cfg.GenesisValidatorsRoot = [32]byte{145, 67, 170, 124, 97, 90, 127, 113, 21, 226, 182, 170, 195, 25, 192, 53, 41, 223, 130, 66, 174, 112, 95, 186, 157, 243, 155, 121, 197, 159, 168, 177}
	cfg.GenesisForkVersion = []byte{0x01, 0x01, 0x70, 0x00}
	cfg.SecondsPerETH1Block = 14
	cfg.DepositChainID = 17000
	cfg.DepositNetworkID = 17000
	cfg.AltairForkEpoch = 0
	cfg.AltairForkVersion = []byte{0x2, 0x1, 0x70, 0x0}
	cfg.BellatrixForkEpoch = 0
	cfg.BellatrixForkVersion = []byte{0x3, 0x1, 0x70, 0x0}
	cfg.CapellaForkEpoch = 256
	cfg.CapellaForkVersion = []byte{0x4, 0x1, 0x70, 0x0}
	cfg.DenebForkEpoch = 29696
	cfg.DenebForkVersion = []byte{0x05, 0x1, 0x70, 0x0}
	cfg.ElectraForkEpoch = 115968 // Mon, Feb 24 at 21:55:12 UTC
	cfg.ElectraForkVersion = []byte{0x06, 0x1, 0x70, 0x0}
	cfg.FuluForkEpoch = 165120 // 2025-10-01 08:48:00 UTC
	cfg.FuluForkVersion = []byte{0x07, 0x1, 0x70, 0x0}
	cfg.GloasForkVersion = []byte{0x08, 0x1, 0x70, 0x0}
	cfg.AttesterSlashingsDisabledEpoch = cfg.FarFutureEpoch
	cfg.HezeForkVersion = []byte{0x09, 0x1, 0x70, 0x0}
	cfg.TerminalTotalDifficulty = "0"
	cfg.DepositContractAddress = "0x4242424242424242424242424242424242424242"
	cfg.EjectionBalance = 28000000000
	cfg.BlobSchedule = []BlobScheduleEntry{
		{
			MaxBlobsPerBlock: 15,
			Epoch:            166400, // 2025-10-07 01:20:00 UTC
		},
		{
			MaxBlobsPerBlock: 21,
			Epoch:            167936, // 2025-10-13 21:10:24 UTC
		},
	}
	cfg.InitializeForkSchedule()
	return cfg
}
