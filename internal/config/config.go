package config

import (
	"github.com/spf13/viper"
)

type Config struct {
	Provider       string
	OllamaEndpoint string
	OllamaModel    string
	GeminiAPIKey   string
	GeminiModel    string
	BatchSize      int
	// FullContentBatchSize and FullContentMaxChars bound the size of the full
	// article cleanup requests. Full articles are much larger than summaries,
	// so they use a smaller batch and truncated input.
	FullContentBatchSize int
	FullContentMaxChars  int
	DBName               string
	LogFile              string
}

func LoadConfig() (*Config, error) {
	viper.SetDefault("llm_provider", "ollama")
	viper.SetDefault("ollama_endpoint", "http://localhost:11434")
	viper.SetDefault("ollama_model", "qwen3.5:4b")
	viper.SetDefault("gemini_api_key", "")
	viper.SetDefault("gemini_model", "gemini-3.1-flash-lite")
	viper.SetDefault("batch_size", 5)
	viper.SetDefault("full_content_batch_size", 3)
	viper.SetDefault("full_content_max_chars", 20000)
	viper.SetDefault("dbname", "news.db")
	viper.SetDefault("log_file", "newsagg.log")

	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")

	_ = viper.ReadInConfig()

	return &Config{
		Provider:             viper.GetString("llm_provider"),
		OllamaEndpoint:       viper.GetString("ollama_endpoint"),
		OllamaModel:          viper.GetString("ollama_model"),
		GeminiAPIKey:         viper.GetString("gemini_api_key"),
		GeminiModel:          viper.GetString("gemini_model"),
		BatchSize:            viper.GetInt("batch_size"),
		FullContentBatchSize: viper.GetInt("full_content_batch_size"),
		FullContentMaxChars:  viper.GetInt("full_content_max_chars"),
		DBName:               viper.GetString("dbname"),
		LogFile:              viper.GetString("log_file"),
	}, nil
}
