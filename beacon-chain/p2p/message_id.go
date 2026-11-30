package p2p

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/encoder"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/math"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// isSegmentTopic reports whether a topic is the execution payload segment topic, whose message
// ids carry the segment's claim ahead of the content id; see segmentgossip.MessageID.
var isSegmentTopic = segmentgossip.TopicMatcher(GossipExecutionPayloadSegmentMessage)

// isAggregateSegmentTopic reports whether a topic is the aggregate segment topic, whose message ids
// carry the chunk's group key and index ahead of the content id of its frame; see
// segmentgossip.AggregateMessageID.
var isAggregateSegmentTopic = segmentgossip.TopicMatcher(GossipAggregateAndProofSegmentMessage)

// MsgID is a content addressable ID function.
//
// On the execution payload segment topic the 20-byte content id below is the tail of a
// 56-byte id whose head names the segment's group root and index, read from the SSZ body. On
// the aggregate segment topic the id has the same form, but its content id is that of the chunk's
// frame without the attachment before it, as pq-silver computes it. Every other topic keeps the
// spec's 20 bytes. See segmentgossip.MessageID and segmentgossip.AggregateMessageID.
//
// Ethereum Beacon Chain spec defines the message ID as:
//
//	The `message-id` of a gossipsub message MUST be the following 20 byte value computed from the message data:
//	If `message.data` has a valid snappy decompression, set `message-id` to the first 20 bytes of the `SHA256` hash of
//	the concatenation of `MESSAGE_DOMAIN_VALID_SNAPPY` with the snappy decompressed message data,
//	i.e. `SHA256(MESSAGE_DOMAIN_VALID_SNAPPY + snappy_decompress(message.data))[:20]`.
//
//	Otherwise, set `message-id` to the first 20 bytes of the `SHA256` hash of
//	the concatenation of `MESSAGE_DOMAIN_INVALID_SNAPPY` with the raw message data,
//	i.e. `SHA256(MESSAGE_DOMAIN_INVALID_SNAPPY + message.data)[:20]`.
func MsgID(pmsg *pubsubpb.Message) string {
	if pmsg == nil || pmsg.Data == nil || pmsg.Topic == nil {
		// Impossible condition that should
		// never be hit.
		msg := make([]byte, 20)
		copy(msg, "invalid")
		return bytesutil.UnsafeCastToString(msg)
	}
	digest, err := ExtractGossipDigest(*pmsg.Topic)
	if err != nil {
		// Impossible condition that should
		// never be hit.
		msg := make([]byte, 20)
		copy(msg, "invalid")
		return bytesutil.UnsafeCastToString(msg)
	}
	_, fEpoch, err := params.ForkDataFromDigest(digest)
	if err != nil {
		// Impossible condition that should
		// never be hit.
		msg := make([]byte, 20)
		copy(msg, "invalid")
		return bytesutil.UnsafeCastToString(msg)
	}
	if fEpoch >= params.BeaconConfig().AltairForkEpoch {
		return postAltairMsgID(pmsg)
	}
	decodedData, err := encoder.DecodeSnappy(pmsg.Data, params.BeaconConfig().MaxPayloadSize)
	if err != nil {
		combinedData := append(params.BeaconConfig().MessageDomainInvalidSnappy[:], pmsg.Data...)
		h := hash.Hash(combinedData)
		return bytesutil.UnsafeCastToString(h[:20])
	}
	combinedData := append(params.BeaconConfig().MessageDomainValidSnappy[:], decodedData...)
	h := hash.Hash(combinedData)
	return bytesutil.UnsafeCastToString(h[:20])
}

// Spec:
// The derivation of the message-id has changed starting with Altair to incorporate the message topic along with the message data.
// These are fields of the Message Protobuf, and interpreted as empty byte strings if missing. The message-id MUST be the following
// 20 byte value computed from the message:
//
// If message.data has a valid snappy decompression, set message-id to the first 20 bytes of the SHA256 hash of the concatenation of
// the following data: MESSAGE_DOMAIN_VALID_SNAPPY, the length of the topic byte string (encoded as little-endian uint64), the topic
// byte string, and the snappy decompressed message data: i.e. SHA256(MESSAGE_DOMAIN_VALID_SNAPPY + uint_to_bytes(uint64(len(message.topic)))
// + message.topic + snappy_decompress(message.data))[:20]. Otherwise, set message-id to the first 20 bytes of the SHA256 hash of the concatenation
// of the following data: MESSAGE_DOMAIN_INVALID_SNAPPY, the length of the topic byte string (encoded as little-endian uint64),
// the topic byte string, and the raw message data: i.e. SHA256(MESSAGE_DOMAIN_INVALID_SNAPPY + uint_to_bytes(uint64(len(message.topic))) + message.topic + message.data)[:20].
func postAltairMsgID(pmsg *pubsubpb.Message) string {
	topic := *pmsg.Topic
	topicLen := len(topic)
	topicLenBytes := bytesutil.Uint64ToBytesLittleEndian(uint64(topicLen)) // topicLen cannot be negative

	gossipPayloadSize := params.BeaconConfig().MaxPayloadSize

	decodedData, err := encoder.DecodeSnappy(pmsg.Data, gossipPayloadSize)
	if err != nil {
		totalLength, err := math.AddInt(
			len(params.BeaconConfig().MessageDomainInvalidSnappy),
			len(topicLenBytes),
			topicLen,
			len(pmsg.Data),
		)
		if err != nil {
			log.WithError(err).Error("Failed to sum lengths of message domain and topic")
			// should never happen
			msg := make([]byte, 20)
			copy(msg, "invalid")
			return bytesutil.UnsafeCastToString(msg)
		}
		if uint64(totalLength) > gossipPayloadSize {
			// this should never happen
			msg := make([]byte, 20)
			copy(msg, "invalid")
			return bytesutil.UnsafeCastToString(msg)
		}
		combinedData := make([]byte, 0, totalLength)
		combinedData = append(combinedData, params.BeaconConfig().MessageDomainInvalidSnappy[:]...)
		combinedData = append(combinedData, topicLenBytes...)
		combinedData = append(combinedData, topic...)
		combinedData = append(combinedData, pmsg.Data...)
		h := hash.Hash(combinedData)
		return bytesutil.UnsafeCastToString(h[:20])
	}
	totalLength, err := math.AddInt(
		len(params.BeaconConfig().MessageDomainValidSnappy),
		len(topicLenBytes),
		topicLen,
		len(decodedData),
	)
	if err != nil {
		log.WithError(err).Error("Failed to sum lengths of message domain and topic")
		// should never happen
		msg := make([]byte, 20)
		copy(msg, "invalid")
		return bytesutil.UnsafeCastToString(msg)
	}
	combinedData := make([]byte, 0, totalLength)
	combinedData = append(combinedData, params.BeaconConfig().MessageDomainValidSnappy[:]...)
	combinedData = append(combinedData, topicLenBytes...)
	combinedData = append(combinedData, topic...)
	combinedData = append(combinedData, decodedData...)
	h := hash.Hash(combinedData)
	contentID := string(h[:20])
	if isAggregateSegmentTopic(topic) {
		if id, ok := segmentgossip.AggregateMessageID(topic, decodedData); ok {
			return id
		}
		return contentID
	}
	if isSegmentTopic(topic) {
		return segmentgossip.MessageID(decodedData, contentID)
	}
	return contentID
}
