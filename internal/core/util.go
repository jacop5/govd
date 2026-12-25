package core

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/govdbot/govd/internal/config"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/plugins"
	"github.com/govdbot/govd/internal/util"
	"github.com/govdbot/govd/internal/util/download"
	"github.com/govdbot/govd/internal/util/libav"
)

var ErrNoMedia = errors.New("no media found")

func parseFormatFromDB(row *database.GetMediaFormatRow) *models.MediaFormat {
	return &models.MediaFormat{
		FormatID:   row.FormatID,
		FileID:     row.FileID,
		Type:       row.Type,
		AudioCodec: row.AudioCodec.MediaCodec,
		VideoCodec: row.VideoCodec.MediaCodec,
		FileSize:   row.FileSize.Int64,
		Duration:   row.Duration.Int32,
		Title:      row.Title.String,
		Artist:     row.Artist.String,
		Width:      row.Width.Int32,
		Height:     row.Height.Int32,
		Bitrate:    row.Bitrate.Int64,
	}
}

func getThumbnail(
	ctx *models.ExtractorContext,
	format *models.MediaFormat,
	filePath string,
) (string, error) {
	fileDir := filepath.Dir(filePath)
	fileName := filepath.Base(filePath)
	fileExt := filepath.Ext(fileName)
	fileBaseName := fileName[:len(fileName)-len(fileExt)]
	thumbnailFilePath := filepath.Join(fileDir, fileBaseName+".jpeg")
	ctx.FilesTracker.Add(thumbnailFilePath)

	if len(format.ThumbnailURL) > 0 {
		file, err := download.DownloadFileInMemory(
			ctx, format.ThumbnailURL,
			format.DownloadSettings,
		)
		if err != nil {
			return "", err
		}
		if file == nil {
			return "", fmt.Errorf("downloaded file is nil")
		}

		var size int
		if format.Type == database.MediaTypeAudio {
			// for audio, use a smaller thumbnail
			size = 320
		}
		bounds, err := util.ImgToJPEG(file, thumbnailFilePath, size)
		if err != nil {
			return "", err
		}
		format.Width = bounds.W
		format.Height = bounds.H
	} else if format.Type == database.MediaTypeVideo {
		return libav.ExtractVideoThumbnail(filePath, thumbnailFilePath)
	}

	return thumbnailFilePath, nil
}

func insertVideoInfo(format *models.MediaFormat, filePath string) {
	duration, width, height := util.ExtractMP4Metadata(filePath)
	if duration == 0 && width == 0 && height == 0 {
		duration, width, height = libav.ExtractVideoMetadata(filePath)
	}
	format.Duration = duration
	format.Width = width
	format.Height = height
}

func formatCaption(media *models.Media, isEnabled bool) string {
	caption := media.Caption
	if len(caption) > 600 {
		caption = caption[:600] + "..."
	}
	formatText := func(s string) string {
		s = strings.ReplaceAll(s, "{{username}}", html.EscapeString(media.AuthorName))
		s = strings.ReplaceAll(s, "{{url}}", html.EscapeString(media.ContentURL))
		s = strings.ReplaceAll(s, "{{text}}", util.Unquote(caption))
		return s
	}
	var description string
	if isEnabled && caption != "" {
		description = formatText(config.Env.CaptionsDescription)
	}
	return formatCaptionHeader(media) + "\n" + description
}

func formatCaptionHeader(media *models.Media) string {
	var header strings.Builder
	header.WriteString("Posted ")
	header.WriteString(formatCaptionLink(media.ContentURL, "post"))
	if media.AuthorName != "" {
		header.WriteString(" by ")
		header.WriteString(formatCaptionLink(media.AuthorURL, media.AuthorName))
	}
	if media.PublishedAt > 0 {
		header.WriteString(" - ")
		header.WriteString(formatTelegramTime(media.PublishedAt))
	}
	return header.String()
}

func formatCaptionLink(rawURL, text string) string {
	escapedText := html.EscapeString(text)
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return escapedText
	}
	return `<a href="` + html.EscapeString(rawURL) + `">` + escapedText + `</a>`
}

func formatTelegramTime(unix int64) string {
	fallback := time.Unix(unix, 0).UTC().Format("Mon, 2 Jan 2006, 15:04 MST")
	return `<tg-time unix="` + strconv.FormatInt(unix, 10) + `" format="wDt">` +
		html.EscapeString(fallback) + `</tg-time>`
}

// utility function to merge audio into video formats with no audio
func mergeFormats(item *models.MediaItem, format *models.DownloadedFormat) {
	if format.Format.Type != database.MediaTypeVideo {
		return
	}
	if format.Format.AudioCodec != "" {
		return
	}
	audioFormat := item.GetDefaultAudioFormat()
	if audioFormat == nil {
		return
	}
	format.Format.AudioCodec = audioFormat.AudioCodec
	format.Format.Plugins = append(
		format.Format.Plugins,
		plugins.MergeAudio,
	)
}
