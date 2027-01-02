package p2p

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	mathRand "math/rand"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	testDB "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/peerdata"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers/scorers"
	testp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/wrapper"
	leakybucket "github.com/OffchainLabs/prysm/v7/container/leaky-bucket"
	ecdsaprysm "github.com/OffchainLabs/prysm/v7/crypto/ecdsa"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	prysmNetwork "github.com/OffchainLabs/prysm/v7/network"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/p2p/discover"
	"github.com/ethereum/go-ethereum/p2p/enode"
	"github.com/ethereum/go-ethereum/p2p/enr"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

var discoveryWaitTime = 1 * time.Second

func createAddrAndPrivKey(t *testing.T) (net.IP, *ecdsa.PrivateKey) {
	ip, err := prysmNetwork.ExternalIPv4()
	require.NoError(t, err, "Could not get ip")
	ipAddr := net.ParseIP(ip)
	temp := t.TempDir()
	randNum := mathRand.Int()
	tempPath := path.Join(temp, strconv.Itoa(randNum))
	require.NoError(t, os.Mkdir(tempPath, 0700))
	pkey, err := privKey(&Config{DataDir: tempPath})
	require.NoError(t, err, "Could not get private key")
	return ipAddr, pkey
}

// createTestNodeWithID creates a LocalNode for testing with deterministic private key
// This is needed for deduplication tests where we need the same node ID across different sequence numbers
func createTestNodeWithID(t *testing.T, id string) *enode.LocalNode {
	// Create a deterministic reader based on the ID for consistent key generation
	h := sha256.New()
	h.Write([]byte(id))
	seedBytes := h.Sum(nil)

	// Create a deterministic reader using the seed
	deterministicReader := bytes.NewReader(seedBytes)

	// Generate the private key using the same approach as the production code
	privKey, _, err := crypto.GenerateSecp256k1Key(deterministicReader)
	require.NoError(t, err)

	// Convert to ECDSA private key for enode usage
	ecdsaPrivKey, err := ecdsaprysm.ConvertFromInterfacePrivKey(privKey)
	require.NoError(t, err)

	db, err := enode.OpenDB("")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	localNode := enode.NewLocalNode(db, ecdsaPrivKey)

	// Set basic properties
	localNode.SetStaticIP(net.ParseIP("127.0.0.1"))
	localNode.Set(enr.TCP(3000))
	localNode.Set(enr.UDP(3000))
	localNode.Set(enr.WithEntry(eth2EnrKey, make([]byte, 16)))

	return localNode
}

// createTestNodeRandom creates a LocalNode for testing using the existing createAddrAndPrivKey function
func createTestNodeRandom(t *testing.T) *enode.LocalNode {
	_, privKey := createAddrAndPrivKey(t)

	db, err := enode.OpenDB("")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	localNode := enode.NewLocalNode(db, privKey)

	// Set basic properties
	localNode.SetStaticIP(net.ParseIP("127.0.0.1"))
	localNode.Set(enr.TCP(3000))
	localNode.Set(enr.UDP(3000))
	localNode.Set(enr.WithEntry(eth2EnrKey, make([]byte, 16)))

	return localNode
}

// setNodeSeq updates a LocalNode to have the specified sequence number
func setNodeSeq(localNode *enode.LocalNode, seq uint64) {
	// Force set the sequence number - we need to update the record seq-1 times
	// because it starts at 1
	currentSeq := localNode.Node().Seq()
	for currentSeq < seq {
		localNode.Set(enr.WithEntry("dummy", currentSeq))
		currentSeq++
	}
}

// setNodeSubnets sets the attestation subnets for a LocalNode
func setNodeSubnets(localNode *enode.LocalNode, attSubnets []uint64) {
	if len(attSubnets) > 0 {
		bitV := bitfield.NewBitvector64()
		for _, subnet := range attSubnets {
			bitV.SetBitAt(subnet, true)
		}
		localNode.Set(enr.WithEntry(attSubnetEnrKey, &bitV))
	}
}

func TestCreateListener(t *testing.T) {
	ipAddr, pkey := createAddrAndPrivKey(t)

	db := testDB.SetupDB(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx:                   t.Context(),
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		cfg:                   &Config{UDPPort: 2200, DB: db},
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}
	listener, err := s.createListener(ipAddr, pkey, nil)
	require.NoError(t, err)
	defer listener.Close()

	assert.Equal(t, true, listener.Self().IP().Equal(ipAddr), "IP address is not the expected type")
	assert.Equal(t, 2200, listener.Self().UDP(), "Incorrect port number")

	pubkey := listener.Self().Pubkey()
	XisSame := pkey.PublicKey.X.Cmp(pubkey.X) == 0
	YisSame := pkey.PublicKey.Y.Cmp(pubkey.Y) == 0

	if !(XisSame && YisSame) {
		t.Error("Pubkey is different from what was used to create the listener")
	}
}

func TestStartDiscV5_DiscoverAllPeers(t *testing.T) {
	ipAddr, pkey := createAddrAndPrivKey(t)
	genesisTime := time.Now()
	genesisValidatorsRoot := make([]byte, 32)

	db := testDB.SetupDB(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx:                   t.Context(),
		cfg:                   &Config{UDPPort: 6000, PingInterval: testPingInterval, DisableLivenessCheck: true, DB: db}, // Use high port to reduce conflicts
		genesisTime:           genesisTime,
		genesisValidatorsRoot: genesisValidatorsRoot,
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}
	bootListener, err := s.createListener(ipAddr, pkey, nil)
	require.NoError(t, err)
	defer bootListener.Close()
	bootNode := bootListener.Self()

	var listeners []*listenerWrapper
	for i := 1; i <= 5; i++ {
		port := 6000 + i // Use unique high ports for peer discovery
		cfg := &Config{
			Discv5BootStrapAddrs: []string{bootNode.String()},
			UDPPort:              uint(port),
			PingInterval:         testPingInterval,
			DisableLivenessCheck: true,
			DB:                   db,
		}
		ipAddr, pkey := createAddrAndPrivKey(t)

		custodyInfoSetLoop := make(chan struct{})
		close(custodyInfoSetLoop)

		s = &Service{
			ctx:                   t.Context(),
			cfg:                   cfg,
			genesisTime:           genesisTime,
			genesisValidatorsRoot: genesisValidatorsRoot,
			custodyInfo:           &custodyInfo{},
			custodyInfoSet:        custodyInfoSetLoop,
		}
		listener, err := s.startDiscoveryV5(ipAddr, pkey)
		assert.NoError(t, err, "Could not start discovery for node")
		listeners = append(listeners, listener)
	}
	defer func() {
		// Close down all peers.
		for _, listener := range listeners {
			listener.Close()
		}
	}()

	var nodes []*enode.Node
	lastListener := listeners[len(listeners)-1]
	require.Eventually(t, func() bool {
		nodes = lastListener.Lookup(bootNode.ID())
		return len(nodes) > 4
	}, 10*time.Second, 100*time.Millisecond, fmt.Errorf("The node's local table doesn't have the expected number of nodes. "+
		"Expected more than or equal to %d but got %d", 4, len(nodes)))
}

func TestCreateLocalNode(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{EnableQUIC: true})
	defer resetCfg()

	testCases := []struct {
		name          string
		cfg           *Config
		expectedError bool
	}{
		{
			name:          "valid config",
			cfg:           &Config{},
			expectedError: false,
		},
		{
			name:          "invalid host address",
			cfg:           &Config{HostAddress: "invalid"},
			expectedError: true,
		},
		{
			name:          "valid host address",
			cfg:           &Config{HostAddress: "192.168.0.1"},
			expectedError: false,
		},
		{
			name:          "valid IPv6 host address",
			cfg:           &Config{HostAddress: "2001:db8::2"},
			expectedError: false,
		},
		{
			name:          "invalid host DNS",
			cfg:           &Config{HostDNS: "invalid"},
			expectedError: true,
		},
		{
			name:          "valid host DNS",
			cfg:           &Config{HostDNS: "www.google.com"},
			expectedError: false,
		},
	}

	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			// Define ports. Use unique ports since this test validates ENR content.
			const (
				udpPort  = 3100
				tcpPort  = 3101
				quicPort = 3102
			)

			custodyRequirement := params.BeaconConfig().CustodyRequirement

			// Create a private key.
			address, privKey := createAddrAndPrivKey(t)

			// Create a service.
			service := &Service{
				genesisTime:           time.Now(),
				genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
				cfg:                   tt.cfg,
				ctx:                   t.Context(),
				custodyInfo:           &custodyInfo{groupCount: custodyRequirement},
				custodyInfoSet:        make(chan struct{}),
			}

			close(service.custodyInfoSet)

			localNode, err := service.createLocalNode(privKey, address, udpPort, tcpPort, quicPort)
			if tt.expectedError {
				require.NotNil(t, err)
				return
			}

			require.NoError(t, err)

			expectedAddress := address
			if tt.cfg != nil && tt.cfg.HostAddress != "" {
				expectedAddress = net.ParseIP(tt.cfg.HostAddress)
			}

			// Check IP.
			// IP is not checked int case of DNS, since it can be resolved to different IPs.
			ipv6 := isIPv6(expectedAddress)
			if tt.cfg == nil || tt.cfg.HostDNS == "" {
				ipKey := "ip"
				if ipv6 {
					ipKey = "ip6"
				}
				ip := new(net.IP)
				require.NoError(t, localNode.Node().Record().Load(enr.WithEntry(ipKey, ip)))
				require.Equal(t, true, ip.Equal(expectedAddress))
				if !ipv6 {
					require.Equal(t, true, localNode.Node().IP().Equal(expectedAddress))
				}
			}

			// Check UDP.
			udp := new(uint16)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry("udp", udp)))
			require.Equal(t, udpPort, localNode.Node().UDP())

			// Check TCP.
			tcp := new(uint16)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry("tcp", tcp)))
			require.Equal(t, tcpPort, localNode.Node().TCP())

			// Check TCP6 and QUIC6 are only advertised alongside an IPv6 address.
			if tt.cfg == nil || tt.cfg.HostDNS == "" {
				tcp6, quic6 := new(uint16), new(uint16)
				errTCP6 := localNode.Node().Record().Load(enr.WithEntry("tcp6", tcp6))
				errQUIC6 := localNode.Node().Record().Load(enr.WithEntry("quic6", quic6))
				if ipv6 {
					require.NoError(t, errTCP6)
					require.NoError(t, errQUIC6)
					require.Equal(t, uint16(tcpPort), *tcp6)
					require.Equal(t, uint16(quicPort), *quic6)
				} else {
					require.Equal(t, true, enr.IsNotFound(errTCP6))
					require.Equal(t, true, enr.IsNotFound(errQUIC6))
				}
			}

			// Check fork is set.
			fork := new([]byte)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry(eth2EnrKey, fork)))
			require.NotEmpty(t, *fork)

			// Check att subnets.
			attSubnets := new([]byte)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry(attSubnetEnrKey, attSubnets)))
			require.DeepSSZEqual(t, []byte{0, 0, 0, 0, 0, 0, 0, 0}, *attSubnets)

			// Check sync committees subnets.
			syncSubnets := new([]byte)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry(syncCommsSubnetEnrKey, syncSubnets)))
			require.DeepSSZEqual(t, []byte{0}, *syncSubnets)

			// Check cgc config.
			custodyGroupCount := new(uint64)
			require.NoError(t, localNode.Node().Record().Load(enr.WithEntry(params.BeaconNetworkConfig().CustodyGroupCountKey, custodyGroupCount)))
			require.Equal(t, custodyRequirement, *custodyGroupCount)
		})
	}
}

func freeUDPPort(t *testing.T) uint {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{})
	require.NoError(t, err)
	port := conn.LocalAddr().(*net.UDPAddr).Port
	require.NoError(t, conn.Close())
	return uint(port)
}

func TestRebootDiscoveryListener(t *testing.T) {
	ipAddr, pkey := createAddrAndPrivKey(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx:            t.Context(),
		genesisTime:    time.Now(),
		cfg:            &Config{UDPPort: freeUDPPort(t), DiscoveryDir: t.TempDir()},
		custodyInfo:    &custodyInfo{},
		custodyInfoSet: custodyInfoSet,
	}

	listener, err := s.startDiscoveryV5(ipAddr, pkey)
	require.NoError(t, err)
	db := listener.LocalNode().Database()
	t.Cleanup(db.Close)
	t.Cleanup(listener.Close)
	initial := listener.Self()

	for range 2 {
		require.NoError(t, listener.RebootListener())
		assert.DeepEqual(t, initial.Record(), listener.Self().Record())
	}

	// A failed reboot must not lose ENR updates or let the seq go backwards.
	s.cfg.Discv5BootStrapAddrs = []string{"invalid"}
	require.ErrorContains(t, "could not bootstrap addr", listener.RebootListener())
	listener.LocalNode().Set(enr.WithEntry(syncCommsSubnetEnrKey, []byte{1}))
	updated := listener.Self()
	require.Equal(t, initial.Seq()+1, updated.Seq())

	s.cfg.Discv5BootStrapAddrs = nil
	require.NoError(t, listener.RebootListener())
	assert.DeepEqual(t, updated.Record(), listener.Self().Record())

	listener.Close()
	require.ErrorContains(t, "listener is closed", listener.RebootListener())
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: int(s.cfg.UDPPort)})
	require.NoError(t, err)
	require.NoError(t, conn.Close())
	db.Close()
	db, err = enode.OpenDB(s.cfg.DiscoveryDir)
	require.NoError(t, err)
	defer db.Close()
	require.Equal(t, updated.Seq(), enode.NewLocalNode(db, pkey).Seq())
}

func TestCreateListener_ReleasesPortAndDBOnError(t *testing.T) {
	ipAddr, pkey := createAddrAndPrivKey(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	for _, tc := range []struct {
		name     string
		breakCfg func(*Config)
		errMsg   string
	}{
		{"invalid bootnode", func(c *Config) { c.Discv5BootStrapAddrs = []string{"invalid"} }, "could not bootstrap addr"},
		{"invalid host address", func(c *Config) { c.HostAddress = "invalid" }, "invalid host address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{UDPPort: freeUDPPort(t), DiscoveryDir: t.TempDir()}
			s := &Service{
				ctx:            t.Context(),
				genesisTime:    time.Now(),
				cfg:            cfg,
				custodyInfo:    &custodyInfo{},
				custodyInfoSet: custodyInfoSet,
			}

			tc.breakCfg(cfg)
			_, err := s.createListener(ipAddr, pkey, nil)
			require.ErrorContains(t, tc.errMsg, err)

			cfg.Discv5BootStrapAddrs, cfg.HostAddress = nil, ""
			listener, err := s.startDiscoveryV5(ipAddr, pkey)
			require.NoError(t, err)
			listener.Close()
			listener.LocalNode().Database().Close()
		})
	}
}

func TestMultiAddrsConversion_InvalidIPAddr(t *testing.T) {
	addr := net.ParseIP("invalidIP")
	_, pkey := createAddrAndPrivKey(t)

	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx:                   t.Context(),
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		cfg:                   &Config{},
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}
	node, err := s.createLocalNode(pkey, addr, 0, 0, 0)
	require.NoError(t, err)
	multiAddr := convertToMultiAddr([]*enode.Node{node.Node()})
	assert.Equal(t, 0, len(multiAddr), "Invalid ip address converted successfully")
}

func TestMultiAddrConversion_OK(t *testing.T) {
	hook := logTest.NewGlobal()
	ipAddr, pkey := createAddrAndPrivKey(t)

	db := testDB.SetupDB(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx: t.Context(),
		cfg: &Config{
			UDPPort:  0, // Use 0 to let OS assign an available port
			TCPPort:  0,
			QUICPort: 0,
			DB:       db,
		},
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}
	listener, err := s.createListener(ipAddr, pkey, nil)
	require.NoError(t, err)
	defer listener.Close()

	_ = convertToMultiAddr([]*enode.Node{listener.Self()})
	require.LogsDoNotContain(t, hook, "Node doesn't have an ip4 address")
	require.LogsDoNotContain(t, hook, "Invalid port, the tcp port of the node is a reserved port")
	require.LogsDoNotContain(t, hook, "Could not get multiaddr")
}

func TestPeersFromStringAddrs_SkipsUnusablePeer(t *testing.T) {
	const validAddr = "/ip4/127.0.0.1/tcp/13000"
	_, pkey := createAddrAndPrivKey(t)

	db, err := enode.OpenDB("")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	localNode := enode.NewLocalNode(db, pkey)
	localNode.Set(enr.TCP(13001))

	addrs, err := PeersFromStringAddrs([]string{validAddr, localNode.Node().String()})
	require.NoError(t, err)
	require.Equal(t, 1, len(addrs))
	assert.Equal(t, validAddr, addrs[0].String())
}

func TestStaticPeering_PeersAreAdded(t *testing.T) {
	const port = uint(6000)
	cs := startup.NewClockSynchronizer()
	cfg := &Config{
		MaxPeers:    30,
		ClockWaiter: cs,
	}
	var staticPeers []string
	var hosts []host.Host
	// setup other nodes
	for i := uint(1); i <= 5; i++ {
		h, _, ipaddr := createHost(t, port+i)
		staticPeers = append(staticPeers, fmt.Sprintf("/ip4/%s/tcp/%d/p2p/%s", ipaddr, port+i, h.ID()))
		hosts = append(hosts, h)
	}

	defer func() {
		for _, h := range hosts {
			if err := h.Close(); err != nil {
				t.Log(err)
			}
		}
	}()

	cfg.TCPPort = 14500
	cfg.UDPPort = 14501
	cfg.StaticPeers = staticPeers
	cfg.StateNotifier = &mock.MockStateNotifier{}
	cfg.NoDiscovery = true
	cfg.DB = testDB.SetupDB(t)

	s, err := NewService(t.Context(), cfg)
	require.NoError(t, err)

	exitRoutine := make(chan bool)
	go func() {
		s.Start()
		<-exitRoutine
	}()
	time.Sleep(50 * time.Millisecond) // Wait for service initialization
	var vr [32]byte
	require.NoError(t, cs.SetClock(startup.NewClock(time.Now(), vr)))
	require.Eventually(t, func() bool {
		return len(s.host.Network().Peers()) == 5
	}, 10*time.Second, 100*time.Millisecond, "Not all peers added to peerstore")
	require.NoError(t, s.Stop())
	exitRoutine <- true
}

func TestHostIsResolved(t *testing.T) {
	host := "dns.google"
	ips := map[string]bool{
		"8.8.8.8":              true,
		"8.8.4.4":              true,
		"2001:4860:4860::8888": true,
		"2001:4860:4860::8844": true,
	}

	db := testDB.SetupDB(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx: t.Context(),
		cfg: &Config{
			HostDNS: host,
			DB:      db,
		},
		genesisTime:           time.Now(),
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}
	ip, key := createAddrAndPrivKey(t)
	list, err := s.createListener(ip, key, nil)
	require.NoError(t, err)

	newIP := list.Self().IP()
	assert.Equal(t, true, ips[newIP.String()], "Did not resolve to expected IP")
}

func TestInboundPeerLimit(t *testing.T) {
	fakePeer := testp2p.NewTestP2P(t)
	s := &Service{
		cfg:       &Config{MaxPeers: 30},
		ipLimiter: leakybucket.NewCollector(ipLimit, ipBurst, 1*time.Second, false),
		peers: peers.NewStatus(t.Context(), &peers.StatusConfig{
			PeerLimit:    30,
			ScorerParams: &scorers.Config{},
		}),
		host: fakePeer.BHost,
	}

	for range 30 {
		_ = addPeer(t, s.peers, peerdata.ConnectionState(ethpb.ConnectionState_CONNECTED), false)
	}

	require.Equal(t, true, s.isPeerAtLimit(all), "not at limit for outbound peers")
	require.Equal(t, false, s.isPeerAtLimit(inbound), "at limit for inbound peers")

	for range highWatermarkBuffer {
		_ = addPeer(t, s.peers, peerdata.ConnectionState(ethpb.ConnectionState_CONNECTED), false)
	}

	require.Equal(t, true, s.isPeerAtLimit(inbound), "not at limit for inbound peers")
}

func TestOutboundPeerThreshold(t *testing.T) {
	fakePeer := testp2p.NewTestP2P(t)
	s := &Service{
		cfg:       &Config{MaxPeers: 30},
		ipLimiter: leakybucket.NewCollector(ipLimit, ipBurst, 1*time.Second, false),
		peers: peers.NewStatus(t.Context(), &peers.StatusConfig{
			PeerLimit:    30,
			ScorerParams: &scorers.Config{},
		}),
		host: fakePeer.BHost,
	}

	for range 2 {
		_ = addPeer(t, s.peers, peerdata.ConnectionState(ethpb.ConnectionState_CONNECTED), true)
	}

	require.Equal(t, true, s.isBelowOutboundPeerThreshold(), "not at outbound peer threshold")

	for range 3 {
		_ = addPeer(t, s.peers, peerdata.ConnectionState(ethpb.ConnectionState_CONNECTED), true)
	}

	require.Equal(t, false, s.isBelowOutboundPeerThreshold(), "still at outbound peer threshold")
}

func TestUDPMultiAddress(t *testing.T) {
	ipAddr, pkey := createAddrAndPrivKey(t)
	genesisTime := time.Now()
	genesisValidatorsRoot := make([]byte, 32)

	db := testDB.SetupDB(t)
	custodyInfoSet := make(chan struct{})
	close(custodyInfoSet)

	s := &Service{
		ctx:                   t.Context(),
		cfg:                   &Config{UDPPort: 2500, DB: db},
		genesisTime:           genesisTime,
		genesisValidatorsRoot: genesisValidatorsRoot,
		custodyInfo:           &custodyInfo{},
		custodyInfoSet:        custodyInfoSet,
	}

	createListener := func(localNode *enode.LocalNode) (*discover.UDPv5, error) {
		return s.createListener(ipAddr, pkey, localNode)
	}
	listener, err := newListener(createListener)
	require.NoError(t, err)
	defer listener.Close()
	s.dv5Listener = listener

	multiAddresses, err := s.DiscoveryAddresses()
	require.NoError(t, err)
	require.Equal(t, true, len(multiAddresses) > 0)
	assert.Equal(t, true, strings.Contains(multiAddresses[0].String(), fmt.Sprintf("%d", 2500)))
	assert.Equal(t, true, strings.Contains(multiAddresses[0].String(), "udp"))
}

func TestMultipleDiscoveryAddresses(t *testing.T) {
	db, err := enode.OpenDB(t.TempDir())
	require.NoError(t, err)
	_, key := createAddrAndPrivKey(t)
	node := enode.NewLocalNode(db, key)
	node.Set(enr.IPv4{127, 0, 0, 1})
	node.Set(enr.IPv6{0x20, 0x01, 0x48, 0x60, 0, 0, 0x20, 0x01, 0, 0, 0, 0, 0, 0, 0x00, 0x68})
	s := &Service{dv5Listener: testp2p.NewMockListener(node, nil)}

	multiAddresses, err := s.DiscoveryAddresses()
	require.NoError(t, err)
	require.Equal(t, 2, len(multiAddresses))
	ipv4Found, ipv6Found := false, false
	for _, address := range multiAddresses {
		s := address.String()
		if strings.Contains(s, "ip4") {
			ipv4Found = true
		} else if strings.Contains(s, "ip6") {
			ipv6Found = true
		}
	}
	assert.Equal(t, true, ipv4Found, "IPv4 discovery address not found")
	assert.Equal(t, true, ipv6Found, "IPv6 discovery address not found")
}

func TestDiscoveryV5_SeqNumber(t *testing.T) {
	db, err := enode.OpenDB(t.TempDir())
	require.NoError(t, err)
	_, key := createAddrAndPrivKey(t)
	node := enode.NewLocalNode(db, key)
	node.Set(enr.IPv4{127, 0, 0, 1})
	currentSeq := node.Seq()
	s := &Service{dv5Listener: testp2p.NewMockListener(node, nil)}
	_, err = s.DiscoveryAddresses()
	require.NoError(t, err)
	newSeq := node.Seq()
	require.Equal(t, currentSeq+1, newSeq) // node seq should increase when discovery starts

	// see that the keys changing, will change the node seq
	_, keyTwo := createAddrAndPrivKey(t)
	nodeTwo := enode.NewLocalNode(db, keyTwo) // use the same db with different key
	nodeTwo.Set(enr.IPv6{0x20, 0x01, 0x48, 0x60, 0, 0, 0x20, 0x01, 0, 0, 0, 0, 0, 0, 0x00, 0x68})
	seqTwo := nodeTwo.Seq()
	assert.NotEqual(t, seqTwo, newSeq)
	sTwo := &Service{dv5Listener: testp2p.NewMockListener(nodeTwo, nil)}
	_, err = sTwo.DiscoveryAddresses()
	require.NoError(t, err)
	assert.Equal(t, seqTwo+1, nodeTwo.Seq())

	// see that reloading the same node with same key and db results in same seq number
	nodeThree := enode.NewLocalNode(db, key)
	assert.Equal(t, node.Seq(), nodeThree.Seq())
}

func TestCorrectUDPVersion(t *testing.T) {
	assert.Equal(t, udp4, udpVersionFromIP(net.IPv4zero), "incorrect network version")
	assert.Equal(t, udp6, udpVersionFromIP(net.IPv6zero), "incorrect network version")
	assert.Equal(t, udp4, udpVersionFromIP(net.IP{200, 20, 12, 255}), "incorrect network version")
	assert.Equal(t, udp6, udpVersionFromIP(net.IP{22, 23, 24, 251, 17, 18, 0, 0, 0, 0, 12, 14, 212, 213, 16, 22}), "incorrect network version")
	// v4 in v6
	assert.Equal(t, udp4, udpVersionFromIP(net.IP{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 212, 213, 16, 22}), "incorrect network version")
}

// addPeer is a helper to add a peer with a given connection state)
func addPeer(t *testing.T, p *peers.Status, state peerdata.ConnectionState, outbound bool) peer.ID {
	// Set up some peers with different states
	mhBytes := []byte{0x11, 0x04}
	idBytes := make([]byte, 4)
	_, err := rand.Read(idBytes)
	require.NoError(t, err)
	mhBytes = append(mhBytes, idBytes...)
	id, err := peer.IDFromBytes(mhBytes)
	require.NoError(t, err)
	dir := network.DirInbound
	if outbound {
		dir = network.DirOutbound
	}
	p.Add(new(enr.Record), id, nil, dir)
	p.SetConnectionState(id, state)
	p.SetMetadata(id, wrapper.WrappedMetadataV0(&ethpb.MetaDataV0{
		SeqNumber: 0,
		Attnets:   bitfield.NewBitvector64(),
	}))
	return id
}

func createAndConnectPeer(t *testing.T, p2pService *testp2p.TestP2P, offset int) {
	// Create the private key.
	privateKeyBytes := make([]byte, 32)
	for i := range 32 {
		privateKeyBytes[i] = byte(offset + i)
	}

	privateKey, err := crypto.UnmarshalSecp256k1PrivateKey(privateKeyBytes)
	require.NoError(t, err)

	// Create the peer.
	peer := testp2p.NewTestP2P(t, libp2p.Identity(privateKey))

	// Add the peer and connect it.
	p2pService.Peers().Add(&enr.Record{}, peer.PeerID(), nil, network.DirOutbound)
	p2pService.Peers().SetConnectionState(peer.PeerID(), peers.Connected)
	p2pService.Connect(peer)
}

// Define the ping count.
var actualPingCount int

type check struct {
	pingCount              int
	metadataSequenceNumber uint64
	attestationSubnets     []uint64
	syncSubnets            []uint64
	custodyGroupCount      *uint64
}

func checkPingCountCacheMetadataRecord(
	t *testing.T,
	service *Service,
	expected check,
) {
	// Check the ping count.
	require.Equal(t, expected.pingCount, actualPingCount)

	// Check the attestation subnets in the cache.
	actualAttestationSubnets := cache.SubnetIDs.GetAllSubnets()
	require.DeepSSZEqual(t, expected.attestationSubnets, actualAttestationSubnets)

	// Check the metadata sequence number.
	actualMetadataSequenceNumber := service.metaData.SequenceNumber()
	require.Equal(t, expected.metadataSequenceNumber, actualMetadataSequenceNumber)

	// Compute expected attestation subnets bits.
	expectedBitV := bitfield.NewBitvector64()
	exists := false

	for _, idx := range expected.attestationSubnets {
		exists = true
		expectedBitV.SetBitAt(idx, true)
	}

	// Check attnets in ENR.
	var actualBitVENR bitfield.Bitvector64
	err := service.dv5Listener.LocalNode().Node().Record().Load(enr.WithEntry(attSubnetEnrKey, &actualBitVENR))
	require.NoError(t, err)
	require.DeepSSZEqual(t, expectedBitV, actualBitVENR)

	// Check attnets in metadata.
	if !exists {
		expectedBitV = nil
	}

	actualBitVMetadata := service.metaData.AttnetsBitfield()
	require.DeepSSZEqual(t, expectedBitV, actualBitVMetadata)

	if expected.syncSubnets != nil {
		// Compute expected sync subnets bits.
		expectedBitS := bitfield.NewBitvector4()
		exists = false

		for _, idx := range expected.syncSubnets {
			exists = true
			expectedBitS.SetBitAt(idx, true)
		}

		// Check syncnets in ENR.
		var actualBitSENR bitfield.Bitvector4
		err := service.dv5Listener.LocalNode().Node().Record().Load(enr.WithEntry(syncCommsSubnetEnrKey, &actualBitSENR))
		require.NoError(t, err)
		require.DeepSSZEqual(t, expectedBitS, actualBitSENR)

		// Check syncnets in metadata.
		if !exists {
			expectedBitS = nil
		}

		actualBitSMetadata := service.metaData.SyncnetsBitfield()
		require.DeepSSZEqual(t, expectedBitS, actualBitSMetadata)
	}

	if expected.custodyGroupCount != nil {
		// Check custody subnet count in ENR.
		var actualCustodyGroupCount uint64
		err := service.dv5Listener.LocalNode().Node().Record().Load(enr.WithEntry(params.BeaconNetworkConfig().CustodyGroupCountKey, &actualCustodyGroupCount))
		require.NoError(t, err)
		require.Equal(t, *expected.custodyGroupCount, actualCustodyGroupCount)

		// Check custody subnet count in metadata.
		actualGroupCountMetadata := service.metaData.CustodyGroupCount()
		require.Equal(t, *expected.custodyGroupCount, actualGroupCountMetadata)
	}
}

func TestRefreshPersistentSubnets(t *testing.T) {
	params.SetupTestConfigCleanup(t)

	// Clean up caches after usage.
	defer cache.SubnetIDs.EmptyAllCaches()
	defer cache.SyncSubnetIDs.EmptyAllCaches()

	const (
		altairForkEpoch = 5
		fuluForkEpoch   = 10
		izarForkEpoch   = 15
	)

	custodyGroupCount := params.BeaconConfig().CustodyRequirement

	// Set up epochs.
	defaultCfg := params.BeaconConfig()
	cfg := defaultCfg.Copy()
	cfg.AltairForkEpoch = altairForkEpoch
	cfg.FuluForkEpoch = fuluForkEpoch
	cfg.IzarForkEpoch = izarForkEpoch
	params.OverrideBeaconConfig(cfg)

	// Compute the number of seconds per epoch.
	secondsPerSlot := params.BeaconConfig().SecondsPerSlot
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	secondsPerEpoch := secondsPerSlot * uint64(slotsPerEpoch)

	testCases := []struct {
		name              string
		epochSinceGenesis uint64
		checks            []check
	}{
		{
			name:              "Phase0",
			epochSinceGenesis: 0,
			checks: []check{
				{
					pingCount:              0,
					metadataSequenceNumber: 0,
					attestationSubnets:     []uint64{},
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{40, 41},
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{40, 41},
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{40, 41},
				},
			},
		},
		{
			name:              "Altair",
			epochSinceGenesis: altairForkEpoch,
			checks: []check{
				{
					pingCount:              0,
					metadataSequenceNumber: 0,
					attestationSubnets:     []uint64{},
					syncSubnets:            nil,
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            nil,
				},
				{
					pingCount:              2,
					metadataSequenceNumber: 2,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            []uint64{1, 2},
				},
				{
					pingCount:              2,
					metadataSequenceNumber: 2,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            []uint64{1, 2},
				},
			},
		},
		{
			name:              "Fulu",
			epochSinceGenesis: fuluForkEpoch,
			checks: []check{
				{
					pingCount:              0,
					metadataSequenceNumber: 0,
					attestationSubnets:     []uint64{},
					syncSubnets:            nil,
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            nil,
					custodyGroupCount:      &custodyGroupCount,
				},
				{
					pingCount:              2,
					metadataSequenceNumber: 2,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            []uint64{1, 2},
					custodyGroupCount:      &custodyGroupCount,
				},
				{
					pingCount:              2,
					metadataSequenceNumber: 2,
					attestationSubnets:     []uint64{40, 41},
					syncSubnets:            []uint64{1, 2},
					custodyGroupCount:      &custodyGroupCount,
				},
			},
		},
		{
			name:              "Izar",
			epochSinceGenesis: izarForkEpoch,
			checks: []check{
				{
					pingCount:              0,
					metadataSequenceNumber: 0,
					attestationSubnets:     []uint64{},
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{0},
					custodyGroupCount:      &custodyGroupCount,
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{0},
					custodyGroupCount:      &custodyGroupCount,
				},
				{
					pingCount:              1,
					metadataSequenceNumber: 1,
					attestationSubnets:     []uint64{0},
					custodyGroupCount:      &custodyGroupCount,
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			const peerOffset = 1

			// Initialize the ping count.
			actualPingCount = 0

			// Create the private key.
			privateKeyBytes := make([]byte, 32)
			for i := range 32 {
				privateKeyBytes[i] = byte(i)
			}

			unmarshalledPrivateKey, err := crypto.UnmarshalSecp256k1PrivateKey(privateKeyBytes)
			require.NoError(t, err)

			privateKey, err := ecdsaprysm.ConvertFromInterfacePrivKey(unmarshalledPrivateKey)
			require.NoError(t, err)

			// Create a p2p service.
			p2p := testp2p.NewTestP2P(t)

			// Create and connect a peer.
			createAndConnectPeer(t, p2p, peerOffset)

			// Create a service.
			service := &Service{
				pingMethod: func(_ context.Context, _ peer.ID) error {
					actualPingCount++
					return nil
				},
				cfg:                   &Config{UDPPort: 0, DB: testDB.SetupDB(t)}, // Use 0 to let OS assign an available port
				peers:                 p2p.Peers(),
				genesisTime:           time.Now().Add(-time.Duration(tc.epochSinceGenesis*secondsPerEpoch) * time.Second),
				genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
				ctx:                   t.Context(),
				custodyInfoSet:        make(chan struct{}),
				custodyInfo:           &custodyInfo{groupCount: custodyGroupCount},
			}

			close(service.custodyInfoSet)

			// Set the listener and the metadata.
			createListener := func(localNode *enode.LocalNode) (*discover.UDPv5, error) {
				return service.createListener(nil, privateKey, localNode)
			}

			listener, err := newListener(createListener)
			require.NoError(t, err)

			service.dv5Listener = listener
			service.metaData = wrapper.WrappedMetadataV0(new(ethpb.MetaDataV0))

			// Run a check.
			checkPingCountCacheMetadataRecord(t, service, tc.checks[0])

			// Refresh the persistent subnets.
			service.RefreshPersistentSubnets()
			time.Sleep(10 * time.Millisecond)

			// Run a check.
			checkPingCountCacheMetadataRecord(t, service, tc.checks[1])

			// Add a sync committee subnet.
			cache.SyncSubnetIDs.AddSyncCommitteeSubnets([]byte{'a'}, altairForkEpoch, []uint64{1, 2}, 1*time.Hour)

			// Refresh the persistent subnets.
			service.RefreshPersistentSubnets()
			time.Sleep(10 * time.Millisecond)

			// Run a check.
			checkPingCountCacheMetadataRecord(t, service, tc.checks[2])

			// Refresh the persistent subnets.
			service.RefreshPersistentSubnets()
			time.Sleep(10 * time.Millisecond)

			// Run a check.
			checkPingCountCacheMetadataRecord(t, service, tc.checks[3])

			var syncnets bitfield.Bitvector4
			inRecord := service.dv5Listener.LocalNode().Node().Record().Load(enr.WithEntry(syncCommsSubnetEnrKey, &syncnets)) == nil
			if tc.epochSinceGenesis >= izarForkEpoch {
				require.Equal(t, false, inRecord)
				require.Equal(t, version.Izar, service.metaData.Version())
				require.DeepEqual(t, bitfield.Bitvector4{0}, service.metaData.SyncnetsBitfield())
			} else if tc.epochSinceGenesis >= altairForkEpoch {
				require.Equal(t, true, inRecord)
			}

			// Clean the test.
			service.dv5Listener.Close()
			cache.SubnetIDs.EmptyAllCaches()
			cache.SyncSubnetIDs.EmptyAllCaches()
		})
	}

	// Reset the config.
	params.OverrideBeaconConfig(defaultCfg)
}

func TestFindPeers_NodeDeduplication(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cache.SubnetIDs.EmptyAllCaches()
	defer cache.SubnetIDs.EmptyAllCaches()

	ctx := t.Context()

	// Create LocalNodes and manipulate sequence numbers
	localNode1 := createTestNodeWithID(t, "node1")
	localNode2 := createTestNodeWithID(t, "node2")
	localNode3 := createTestNodeWithID(t, "node3")

	// Create different sequence versions of node1
	setNodeSeq(localNode1, 1)
	node1_seq1 := localNode1.Node()
	setNodeSeq(localNode1, 2)
	node1_seq2 := localNode1.Node() // Same ID, higher seq
	setNodeSeq(localNode1, 3)
	node1_seq3 := localNode1.Node() // Same ID, even higher seq

	// Other nodes with seq 1
	node2_seq1 := localNode2.Node()
	node3_seq1 := localNode3.Node()

	tests := []struct {
		name          string
		nodes         []*enode.Node
		missingPeers  uint
		expectedCount int
		description   string
		eval          func(t *testing.T, result []*enode.Node)
	}{
		{
			name: "No duplicates - all unique nodes",
			nodes: []*enode.Node{
				node2_seq1,
				node3_seq1,
			},
			missingPeers:  2,
			expectedCount: 2,
			description:   "Should return all unique nodes without deduplication",
			eval:          nil, // No special validation needed
		},
		{
			name: "Duplicate with lower seq comes first - should replace",
			nodes: []*enode.Node{
				node1_seq1,
				node1_seq2, // Higher seq, should replace
				node2_seq1, // Different node added after duplicates are processed
			},
			missingPeers:  2, // Need 2 peers so we process all nodes
			expectedCount: 2, // Should get node1 (with higher seq) and node2
			description:   "Should keep node with higher sequence number when duplicate found",
			eval: func(t *testing.T, result []*enode.Node) {
				// Should have node2 and node1 with higher seq (node1_seq2)
				foundNode1WithHigherSeq := false
				for _, node := range result {
					if node.ID() == node1_seq2.ID() {
						require.Equal(t, node1_seq2.Seq(), node.Seq(), "Node1 should have higher seq")
						foundNode1WithHigherSeq = true
					}
				}
				require.Equal(t, true, foundNode1WithHigherSeq, "Should have node1 with higher seq")
			},
		},
		{
			name: "Duplicate with higher seq comes first - should keep existing",
			nodes: []*enode.Node{
				node1_seq3, // Higher seq
				node1_seq2, // Lower seq, should be skipped (continue branch)
				node1_seq1, // Even lower seq, should also be skipped (continue branch)
				node2_seq1, // Different node added after duplicates are processed
			},
			missingPeers:  2,
			expectedCount: 2,
			description:   "Should keep existing node when it has higher sequence number and skip all lower seq duplicates",
			eval: func(t *testing.T, result []*enode.Node) {
				// Should have kept the node with highest seq (node1_seq3)
				foundNode1WithHigherSeq := false
				for _, node := range result {
					if node.ID() == node1_seq3.ID() {
						require.Equal(t, node1_seq3.Seq(), node.Seq(), "Node1 should have highest seq")
						foundNode1WithHigherSeq = true
					}
				}
				require.Equal(t, true, foundNode1WithHigherSeq, "Should have node1 with highest seq")
			},
		},
		{
			name: "Multiple duplicates with increasing seq",
			nodes: []*enode.Node{
				node1_seq1,
				node1_seq2, // Should replace seq1
				node1_seq3, // Should replace seq2
				node2_seq1, // Different node added after duplicates are processed
			},
			missingPeers:  2,
			expectedCount: 2,
			description:   "Should keep updating to highest sequence number",
			eval: func(t *testing.T, result []*enode.Node) {
				// Should have the node with highest seq (node1_seq3)
				foundNode1WithHigherSeq := false
				for _, node := range result {
					if node.ID() == node1_seq3.ID() {
						require.Equal(t, node1_seq3.Seq(), node.Seq(), "Node1 should have highest seq")
						foundNode1WithHigherSeq = true
					}
				}
				require.Equal(t, true, foundNode1WithHigherSeq, "Should have node1 with highest seq")
			},
		},
		{
			name: "Duplicate with equal seq comes after - should skip",
			nodes: []*enode.Node{
				node1_seq2, // First occurrence
				node1_seq2, // Same exact node instance, should be skipped (continue branch for >= case)
				node2_seq1, // Different node
			},
			missingPeers:  2,
			expectedCount: 2,
			description:   "Should skip duplicate with equal sequence number",
			eval: func(t *testing.T, result []*enode.Node) {
				// Should have exactly one instance of node1_seq2 and one instance of node2_seq1
				foundNode1 := false
				foundNode2 := false
				for _, node := range result {
					if node.ID() == node1_seq2.ID() {
						require.Equal(t, node1_seq2.Seq(), node.Seq(), "Node1 should have the expected seq")
						require.Equal(t, false, foundNode1, "Should have only one instance of node1") // Ensure no duplicates
						foundNode1 = true
					}
					if node.ID() == node2_seq1.ID() {
						foundNode2 = true
					}
				}
				require.Equal(t, true, foundNode1, "Should have node1")
				require.Equal(t, true, foundNode2, "Should have node2")
			},
		},
		{
			name: "Mix of unique and duplicate nodes",
			nodes: []*enode.Node{
				node1_seq1,
				node2_seq1,
				node1_seq2, // Should replace node1_seq1
				node3_seq1,
				node1_seq3, // Should replace node1_seq2
			},
			missingPeers:  3,
			expectedCount: 3,
			description:   "Should handle mix of unique nodes and duplicates correctly",
			eval:          nil, // Basic count validation is sufficient
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakePeer := testp2p.NewTestP2P(t)

			s := &Service{
				cfg: &Config{
					MaxPeers: 30,
				},
				genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
				peers: peers.NewStatus(ctx, &peers.StatusConfig{
					PeerLimit:    30,
					ScorerParams: &scorers.Config{},
				}),
				host: fakePeer.BHost,
			}

			localNode := createTestNodeRandom(t)
			mockIter := testp2p.NewMockIterator(tt.nodes)
			s.dv5Listener = testp2p.NewMockListener(localNode, mockIter)

			ctxWithTimeout, cancel := context.WithTimeout(ctx, 1*time.Second)
			defer cancel()

			result, err := s.findPeers(ctxWithTimeout, tt.missingPeers)

			require.NoError(t, err, tt.description)
			require.Equal(t, tt.expectedCount, len(result), tt.description)

			if tt.eval != nil {
				tt.eval(t, result)
			}
		})
	}
}

// callbackIterator allows us to execute callbacks at specific points during iteration
type callbackIterator struct {
	nodes     []*enode.Node
	index     int
	callbacks map[int]func() // map from index to callback function
}

func (c *callbackIterator) Next() bool {
	// Execute callback before checking if we can continue (if one exists)
	if callback, exists := c.callbacks[c.index]; exists {
		callback()
	}

	return c.index < len(c.nodes)
}

func (c *callbackIterator) Node() *enode.Node {
	if c.index >= len(c.nodes) {
		return nil
	}

	node := c.nodes[c.index]
	c.index++
	return node
}

func (c *callbackIterator) Close() {
	// Nothing to clean up for this simple implementation
}

func TestFindPeers_received_bad_existing_node(t *testing.T) {
	// This test successfully triggers delete(nodeByNodeID, node.ID()) in subnets.go by:
	// 1. Processing node1_seq1 first (passes filterPeer, gets added to map
	// 2. Callback marks peer as bad before processing node1_seq2"
	// 3. Processing node1_seq2 (fails filterPeer, triggers delete since ok=true
	params.SetupTestConfigCleanup(t)
	cache.SubnetIDs.EmptyAllCaches()
	defer cache.SubnetIDs.EmptyAllCaches()

	// Create LocalNode with same ID but different sequences
	localNode1 := createTestNodeWithID(t, "testnode")
	node1_seq1 := localNode1.Node() // Get current node
	currentSeq := node1_seq1.Seq()
	setNodeSeq(localNode1, currentSeq+1) // Increment sequence by 1
	node1_seq2 := localNode1.Node()      // This should have higher seq

	// Additional node to ensure we have enough peers to process
	localNode2 := createTestNodeWithID(t, "othernode")
	node2 := localNode2.Node()

	fakePeer := testp2p.NewTestP2P(t)

	service := &Service{
		cfg: &Config{
			MaxPeers: 30,
		},
		genesisValidatorsRoot: bytesutil.PadTo([]byte{'A'}, 32),
		peers: peers.NewStatus(t.Context(), &peers.StatusConfig{
			PeerLimit:    30,
			ScorerParams: &scorers.Config{},
		}),
		host: fakePeer.BHost,
	}

	// Create iterator with callback that marks peer as bad before processing node1_seq2
	iter := &callbackIterator{
		nodes: []*enode.Node{node1_seq1, node1_seq2, node2},
		index: 0,
		callbacks: map[int]func(){
			1: func() { // Before processing node1_seq2 (index 1)
				// Mark peer as bad before processing node1_seq2
				peerData, _, _ := convertToAddrInfo(node1_seq2)
				if peerData != nil {
					service.peers.Add(node1_seq2.Record(), peerData.ID, nil, network.DirUnknown)
					// Mark as bad peer - need enough increments to exceed threshold (6)
					for range 10 {
						service.peers.Scorers().BadResponsesScorer().Increment(peerData.ID)
					}
				}
			},
		},
	}

	localNode := createTestNodeRandom(t)
	service.dv5Listener = testp2p.NewMockListener(localNode, iter)

	// Run findPeers - node1_seq1 gets processed first, then callback marks peer bad, then node1_seq2 fails
	ctxWithTimeout, cancel := context.WithTimeout(t.Context(), 1*time.Second)
	defer cancel()

	result, err := service.findPeers(ctxWithTimeout, 3)

	require.NoError(t, err)
	require.Equal(t, 1, len(result))
}

func TestGetPort_ZeroPortTreatedAsAbsent(t *testing.T) {
	localNode := createTestNodeRandom(t)
	localNode.Set(enr.TCP(0))

	port, ok, err := getPort(localNode.Node(), tcp)

	require.NoError(t, err)
	require.Equal(t, false, ok)
	require.Equal(t, uint(0), port)
}

func TestRetrieveMultiAddrsFromNode_IPv6Ports(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{EnableQUIC: true})
	defer resetCfg()

	_, pkey := createAddrAndPrivKey(t)
	ip6 := enr.IPv6(net.ParseIP("2001:db8::2"))

	tests := []struct {
		name    string
		entries []enr.Entry
		want    []string
	}{
		{
			name:    "ipv6-only peer uses tcp6 and quic6",
			entries: []enr.Entry{ip6, enr.TCP6(30324), enr.QUIC6(30325)},
			want:    []string{"/ip6/2001:db8::2/udp/30325/quic-v1/", "/ip6/2001:db8::2/tcp/30324/"},
		},
		{
			name:    "ipv6 peer falls back to quic when quic6 is absent",
			entries: []enr.Entry{ip6, enr.TCP6(30324), enr.QUIC(30305)},
			want:    []string{"/ip6/2001:db8::2/udp/30305/quic-v1/", "/ip6/2001:db8::2/tcp/30324/"},
		},
		{
			name:    "ipv6 peer falls back to tcp and quic when tcp6 and quic6 are malformed",
			entries: []enr.Entry{ip6, enr.TCP(30304), enr.QUIC(30305), enr.WithEntry("tcp6", "malformed"), enr.WithEntry("quic6", "malformed")},
			want:    []string{"/ip6/2001:db8::2/udp/30305/quic-v1/", "/ip6/2001:db8::2/tcp/30304/"},
		},
		{
			name:    "dual-stack peer with global ipv6 prefers tcp6 over tcp",
			entries: []enr.Entry{enr.IPv4{192, 168, 77, 2}, enr.TCP(30304), ip6, enr.TCP6(30324)},
			want:    []string{"/ip6/2001:db8::2/tcp/30324/"},
		},
		{
			name:    "ipv6 peer falls back to tcp when tcp6 is absent",
			entries: []enr.Entry{ip6, enr.TCP(30304)},
			want:    []string{"/ip6/2001:db8::2/tcp/30304/"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var record enr.Record
			for _, entry := range tt.entries {
				record.Set(entry)
			}
			require.NoError(t, enode.SignV4(&record, pkey))
			node, err := enode.New(enode.ValidSchemes, &record)
			require.NoError(t, err)

			addrs, err := retrieveMultiAddrsFromNode(node)
			require.NoError(t, err)
			require.Equal(t, len(tt.want), len(addrs))
			for i, want := range tt.want {
				assert.StringContains(t, want, addrs[i].String())
			}
		})
	}
}
