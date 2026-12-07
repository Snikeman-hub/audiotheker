package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bogem/id3v2/v2"
	"github.com/hasura/go-graphql-client"
	"github.com/spf13/cobra"
)

var graphqlEndPoint = "https://api.ardaudiothek.de/graphql"

type QueryType int64

const (
	Episode QueryType = iota
	Collection
	Program
	Unknown
)

type File struct {
	url          string
	fileName     string
	programTitle string
	episodeTitle string
	coverURL     string
}

var (
	audiobookshelfMode bool
	authorOverride     string
)

var nonAlphanumericRegex = regexp.MustCompile(`[^a-zA-Z0-9 äÄöÖüÜ\-\_]+`)
var unsafePathRegex = regexp.MustCompile(`[<>:"\\|?*]+`)

var (
	programPattern    = regexp.MustCompile(`^https:\/\/(?:www\.)?(?:ardaudiothek|ardsounds)\.de\/sendung\/(?:.*\/)?(urn:ard:[a-zA-Z0-9:_-]+|\d+)$`)
	collectionPattern = regexp.MustCompile(`^https:\/\/(?:www\.)?(?:ardaudiothek|ardsounds)\.de\/sammlung\/(?:.*\/)?(urn:ard:[a-zA-Z0-9:_-]+|\d+)$`)
	episodePattern    = regexp.MustCompile(`^https:\/\/(?:www\.)?(?:ardaudiothek|ardsounds)\.de\/episode\/(?:.*\/)?(urn:ard:[a-zA-Z0-9:_-]+|\d+)$`)
)

func toFileName(episodeTitle string, programTitle string) string {
	value := programTitle + "_-_" + episodeTitle
	return strings.Replace(nonAlphanumericRegex.ReplaceAllString(strings.Replace(value, "/", "_", -1), ""), " ", "_", -1)
}

func sanitizePathSegment(name string) string {
	name = strings.ReplaceAll(name, "/", "-")
	name = unsafePathRegex.ReplaceAllString(name, "")
	name = strings.Join(strings.Fields(name), " ")
	return strings.TrimSpace(name)
}

func resolveCoverURL(raw string) string {
	if raw == "" {
		return ""
	}
	return strings.ReplaceAll(raw, "{width}", "1024")
}

func fetchBytes(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Bad HTTP status: %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func tagMP3(mp3Path string, file File, coverBytes []byte) error {
	tag, err := id3v2.Open(mp3Path, id3v2.Options{Parse: true})
	if err != nil {
		return err
	}
	defer tag.Close()

	tag.SetDefaultEncoding(id3v2.EncodingUTF8)
	tag.SetTitle(file.episodeTitle)
	tag.SetAlbum(file.episodeTitle)

	if file.programTitle != "" {
		tag.DeleteFrames("TXXX")
		tag.AddUserDefinedTextFrame(id3v2.UserDefinedTextFrame{
			Encoding:    id3v2.EncodingUTF8,
			Description: "SERIES",
			Value:       file.programTitle,
		})
		if m := regexp.MustCompile(`(?i)Folge\s+(\d+)`).FindStringSubmatch(file.episodeTitle); m != nil {
			tag.AddUserDefinedTextFrame(id3v2.UserDefinedTextFrame{
				Encoding:    id3v2.EncodingUTF8,
				Description: "SERIES-PART",
				Value:       strings.TrimLeft(m[1], "0"),
			})
		}
	}

	artist := file.programTitle
	if authorOverride != "" {
		artist = authorOverride
	}
	tag.SetArtist(artist)
	tag.AddTextFrame("TPE2", id3v2.EncodingUTF8, artist)
	tag.SetGenre("Hörspiel")
	tag.AddTextFrame("TLAN", id3v2.EncodingUTF8, "DEU")

	if len(coverBytes) > 0 {
		tag.DeleteFrames("APIC")
		tag.AddAttachedPicture(id3v2.PictureFrame{
			Encoding:    id3v2.EncodingUTF8,
			MimeType:    "image/jpeg",
			PictureType: id3v2.PTFrontCover,
			Description: "Cover",
			Picture:     coverBytes,
		})
	}

	return tag.Save()
}

func downloadFile(file File, targetDirectory string, coverCache map[string][]byte) error {
	fileExtension := filepath.Ext(strings.SplitN(path.Base(file.url), "?", 2)[0])
	if fileExtension == "" {
		fileExtension = ".mp3"
	}

	var filePath string
	var epDir string
	var coverBytes []byte

	if audiobookshelfMode {
		safeProg := sanitizePathSegment(file.programTitle)
		safeEp := sanitizePathSegment(file.episodeTitle)
		progDir := filepath.Join(targetDirectory, safeProg)
		epDir = filepath.Join(progDir, safeEp)
		if err := os.MkdirAll(epDir, 0o775); err != nil {
			return err
		}

		if file.coverURL != "" {
			if cached, ok := coverCache[file.coverURL]; ok {
				coverBytes = cached
			} else if b, err := fetchBytes(file.coverURL); err == nil {
				coverBytes = b
				coverCache[file.coverURL] = b
				_ = os.WriteFile(filepath.Join(progDir, "cover.jpg"), b, 0o664)
			}
			if len(coverBytes) > 0 {
				epCover := filepath.Join(epDir, "cover.jpg")
				if _, err := os.Stat(epCover); os.IsNotExist(err) {
					_ = os.WriteFile(epCover, coverBytes, 0o664)
				}
			}
		}

		filePath = filepath.Join(epDir, safeEp+fileExtension)
		if info, err := os.Stat(filePath); err == nil && info.Size() > 1_000_000 {
			fmt.Printf("Skipping existing: %s\n", filePath)
			return nil
		}
	} else {
		filePath = filepath.Join(targetDirectory, file.fileName+fileExtension)
	}

	tmpPath := filePath + ".tmp"
	out, createFileErr := os.Create(tmpPath)
	if createFileErr != nil {
		return createFileErr
	}

	httpResponse, httpErr := http.Get(file.url)
	if httpErr != nil {
		out.Close()
		_ = os.Remove(tmpPath)
		return httpErr
	}
	defer httpResponse.Body.Close()

	if httpResponse.StatusCode != http.StatusOK {
		out.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("Bad HTTP status: %s", httpResponse.Status)
	}

	if _, copyError := io.Copy(out, httpResponse.Body); copyError != nil {
		out.Close()
		_ = os.Remove(tmpPath)
		return copyError
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	if audiobookshelfMode && strings.EqualFold(fileExtension, ".mp3") {
		if err := tagMP3(tmpPath, file, coverBytes); err != nil {
			fmt.Printf("Warning: tagging %s failed: %v\n", filePath, err)
		}
	}

	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	fmt.Printf("Downloaded: %s\n", filePath)
	return nil
}

func pickEpisodeTitle(nodeTitle, audioTitle string) string {
	if nodeTitle != "" {
		return nodeTitle
	}
	return audioTitle
}

func extractDownloadUrls(items ItemsConnection) []File {
	var files []File

	for _, node := range items.Nodes {
		coverURL := resolveCoverURL(node.ProgramSet.Image.Url1X1)
		for _, audio := range node.Audios {
			if audio.DownloadUrl != "" {
				epTitle := pickEpisodeTitle(node.Title, audio.Title)
				files = append(files, File{
					url:          audio.DownloadUrl,
					fileName:     toFileName(epTitle, node.ProgramSet.Title),
					programTitle: node.ProgramSet.Title,
					episodeTitle: epTitle,
					coverURL:     coverURL,
				})
			}
		}
	}

	return files
}

func extractQueryId(rawURL string) (string, QueryType) {
	normalizedUrl := strings.SplitN(rawURL, "?", 2)[0]
	normalizedUrl = strings.TrimSuffix(normalizedUrl, "/")

	if matches := programPattern.FindStringSubmatch(normalizedUrl); matches != nil {
		return matches[1], Program
	}
	if matches := collectionPattern.FindStringSubmatch(normalizedUrl); matches != nil {
		return matches[1], Collection
	}
	if matches := episodePattern.FindStringSubmatch(normalizedUrl); matches != nil {
		return matches[1], Episode
	}

	return "", Unknown
}

type ItemsConnection struct {
	PageInfo struct {
		HasNextPage bool
		EndCursor   string
	}
	Nodes []struct {
		Title      string
		ProgramSet struct {
			Title string
			Image struct {
				Url1X1 string `graphql:"url1X1"`
			}
		}
		Audios []struct {
			Title       string
			DownloadUrl string
		}
	}
}

type ProgramResponse struct {
	Result struct {
		Items ItemsConnection
	}
}

type CollectionResponse struct {
	Result struct {
		Items ItemsConnection
	}
}

func getProgramUrls(queryId string) ([]File, error) {
	query := `query ProgramSetEpisodesQuery($id: ID!, $count: Int!, $cursor: Cursor) {
		result: programSet(id: $id) {
			items(
				first: $count
				after: $cursor
				orderBy: PUBLISH_DATE_DESC
				filter: { isPublished: { equalTo: true } }
			) {
				pageInfo {
					hasNextPage
					endCursor
				}
				nodes {
					title
					programSet {
						title
						image {
							url1X1
						}
					}
					audios {
						title
						downloadUrl
					}
				}
			}
		}
  	}`

	var allFiles []File
	var cursor *string

	for {
		variables := map[string]interface{}{
			"id":     queryId,
			"count":  100,
			"cursor": cursor,
		}

		var response ProgramResponse
		if err := sendGraphQlQuery(query, variables, &response); err != nil {
			return nil, err
		}

		allFiles = append(allFiles, extractDownloadUrls(response.Result.Items)...)

		if !response.Result.Items.PageInfo.HasNextPage || response.Result.Items.PageInfo.EndCursor == "" {
			break
		}
		next := response.Result.Items.PageInfo.EndCursor
		cursor = &next
	}

	return allFiles, nil
}

func getCollectionUrls(queryId string) ([]File, error) {
	query := `query EpisodesQuery($id: ID!, $limit: Int!, $offset: Int!) {
		result: editorialCollection(id: $id, offset: $offset, limit: $limit) {
			items {
				pageInfo {
					hasNextPage
					endCursor
				}
				nodes {
					title
					programSet {
						title
						image {
							url1X1
						}
					}
					audios {
						title
						downloadUrl
					}
				}
			}
		}
	}`

	var allFiles []File
	offset := 0
	const pageSize = 100

	for {
		variables := map[string]interface{}{
			"id":     queryId,
			"offset": offset,
			"limit":  pageSize,
		}

		var response CollectionResponse
		if err := sendGraphQlQuery(query, variables, &response); err != nil {
			return nil, err
		}

		allFiles = append(allFiles, extractDownloadUrls(response.Result.Items)...)

		if len(response.Result.Items.Nodes) < pageSize {
			break
		}
		offset += pageSize
	}

	return allFiles, nil
}

func getEpisodeUrls(queryId string) ([]File, error) {
	type ItemResponse struct {
		Result struct {
			Title      string
			ProgramSet struct {
				Title string
				Image struct {
					Url1X1 string `graphql:"url1X1"`
				}
			}
			Audios []struct {
				Title       string
				DownloadUrl *string
			}
		}
	}

	query := `query EpisodeQuery($id: ID!) {
		result: item(id: $id) {
			title
			programSet {
				title
				image {
					url1X1
				}
			}
		  	audios {
				title
				downloadUrl
		  	}
		}
	}`
	variables := map[string]interface{}{
		"id": queryId,
	}

	var response ItemResponse
	if err := sendGraphQlQuery(query, variables, &response); err != nil {
		return nil, err
	}

	coverURL := resolveCoverURL(response.Result.ProgramSet.Image.Url1X1)
	var files []File
	for _, audio := range response.Result.Audios {
		if audio.DownloadUrl != nil && *audio.DownloadUrl != "" {
			epTitle := pickEpisodeTitle(response.Result.Title, audio.Title)
			files = append(files, File{
				url:          *audio.DownloadUrl,
				fileName:     toFileName(epTitle, response.Result.ProgramSet.Title),
				programTitle: response.Result.ProgramSet.Title,
				episodeTitle: epTitle,
				coverURL:     coverURL,
			})
		}
	}

	return files, nil
}

func sendGraphQlQuery(query string, variables map[string]interface{}, response interface{}) error {
	client := graphql.NewClient(graphqlEndPoint, nil)

	rawGraphqlResponse, graphQlErr := client.ExecRaw(context.Background(), query, variables)
	if graphQlErr != nil {
		return graphQlErr
	}

	if jsonError := json.Unmarshal(rawGraphqlResponse, &response); jsonError != nil {
		return jsonError
	}

	return nil
}

func getDownloadUrls(url string) ([]File, error) {
	queryId, queryType := extractQueryId(url)

	switch queryType {
	case Episode:
		return getEpisodeUrls(queryId)

	case Collection:
		return getCollectionUrls(queryId)

	case Program:
		return getProgramUrls(queryId)

	default:
		return nil, fmt.Errorf("URL is not supported: %s", url)
	}
}

func init() {
	DownloadCmd.Flags().BoolVarP(&audiobookshelfMode, "audiobookshelf", "a", false, "Organize downloads in Audiobookshelf folders with cover.jpg and ID3 tags")
	DownloadCmd.Flags().StringVar(&authorOverride, "author", "", "Override ID3 artist/author tag in Audiobookshelf mode")
}

var DownloadCmd = &cobra.Command{
	Use:   "download [URL] [targetDirectory]",
	Short: "Download all episodes of a program/collection or an individual episode in the ARD Audiothek / ARD Sounds.",
	Long:  "Download all episodes of a program/collection or an individual episode in the ARD Audiothek / ARD Sounds.",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		run(args[0], args[1])
	},
}

func run(url string, targetDirectory string) {
	files, err := getDownloadUrls(url)

	if err != nil {
		panic(err)
	}

	coverCache := make(map[string][]byte)
	for _, file := range files {
		downloadErr := downloadFile(file, targetDirectory, coverCache)

		if downloadErr != nil {
			fmt.Printf("Downloading file %s failed with error: %v\n", file.url, downloadErr)
		}
	}
}
