module ReZeroTsu

go 1.27.3

require (
	github.com/bwmarrin/discordgo v0.29.1-0.20260214123928-f43dd94faaac
	github.com/gorilla/websocket v1.5.3
	github.com/servusdei2018/shards/v2 v2.6.5
	go.mongodb.org/mongo-driver/v2 v2.11.0
)

require (
	github.com/klauspost/compress v1.21.0 // indirect
	github.com/xdg-go/scram v1.4.1 // indirect
	github.com/xdg-go/stringprep v1.0.5 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	golang.org/x/crypto v0.62.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/bwmarrin/discordgo => ./third_party/discordgo
