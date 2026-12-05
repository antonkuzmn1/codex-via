package bot

import "errors"

var (
	errGenerationTimeout = errors.New("generation timed out")
	ErrGenerationStart   = errors.New("could not start Codex")
	ErrGenerationExit    = errors.New("Codex exited unsuccessfully")
	ErrGenerationEmpty   = errors.New("Codex returned no reply")
)

func generationErrorText(err error) string {
	switch {
	case errors.Is(err, errGenerationTimeout):
		return "Generation timed out. Try again."
	case errors.Is(err, ErrGenerationStart):
		return "Could not start Codex. Try again."
	case errors.Is(err, ErrGenerationEmpty):
		return "Codex returned no reply. Try again."
	default:
		return "Generation failed. Try again."
	}
}
