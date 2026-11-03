package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"strings"
)

const projectIconMaxBytes = 1 << 20

// normalizeProjectIcon проверяет ограниченное PNG/JPEG и возвращает PNG без метаданных размером до 128×128.
func normalizeProjectIcon(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	invalid := errors.New("icon must be a PNG or JPEG data URL up to 1 MiB and 2048×2048 pixels")
	if len(value) > base64.StdEncoding.EncodedLen(projectIconMaxBytes)+32 {
		return "", invalid
	}
	prefix, encoded, found := strings.Cut(value, ",")
	if !found || (prefix != "data:image/png;base64" && prefix != "data:image/jpeg;base64") {
		return "", invalid
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) > projectIconMaxBytes {
		return "", invalid
	}
	configuration, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || "data:image/"+format+";base64" != prefix || configuration.Width < 1 || configuration.Height < 1 || configuration.Width > 2048 || configuration.Height > 2048 {
		return "", invalid
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", invalid
	}
	width, height := configuration.Width, configuration.Height
	if max(width, height) > 128 {
		width = max(1, width*128/max(configuration.Width, configuration.Height))
		height = max(1, height*128/max(configuration.Width, configuration.Height))
	}
	normalized := source
	if width != configuration.Width || height != configuration.Height {
		// Усредняем premultiplied-каналы, чтобы прозрачные края не получали цветных ореолов.
		target := image.NewRGBA(image.Rect(0, 0, width, height))
		for targetY := range height {
			for targetX := range width {
				var red, green, blue, alpha, count uint64
				for sourceY := targetY * configuration.Height / height; sourceY < (targetY+1)*configuration.Height/height; sourceY++ {
					for sourceX := targetX * configuration.Width / width; sourceX < (targetX+1)*configuration.Width/width; sourceX++ {
						pixelRed, pixelGreen, pixelBlue, pixelAlpha := source.At(sourceX, sourceY).RGBA()
						red += uint64(pixelRed)
						green += uint64(pixelGreen)
						blue += uint64(pixelBlue)
						alpha += uint64(pixelAlpha)
						count++
					}
				}
				target.SetRGBA(targetX, targetY, color.RGBA{R: uint8(red / count >> 8), G: uint8(green / count >> 8), B: uint8(blue / count >> 8), A: uint8(alpha / count >> 8)})
			}
		}
		normalized = target
	}
	var output bytes.Buffer
	if err := png.Encode(&output, normalized); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(output.Bytes()), nil
}
