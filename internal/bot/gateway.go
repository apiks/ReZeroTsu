package bot

import (
	"ReZeroTsu/internal/logger"

	"github.com/bwmarrin/discordgo"
)

// Gateway link handlers: one log line each time a shard loses, regains or resumes its connection, so a shard that
// drops and never comes back shows in the log as a "disconnected" with no line after it.

func onShardDisconnect(s *discordgo.Session, _ *discordgo.Disconnect) {
	logger.For("bot").Warn("shard disconnected", "shard_id", s.ShardID)
}

func onShardConnect(s *discordgo.Session, _ *discordgo.Connect) {
	logger.For("bot").Info("shard connected", "shard_id", s.ShardID)
}

func onShardResumed(s *discordgo.Session, _ *discordgo.Resumed) {
	logger.For("bot").Info("shard resumed", "shard_id", s.ShardID)
}
