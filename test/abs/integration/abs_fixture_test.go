//go:build abs_integration

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeeftor/abs-mcp/internal/abs"
	"github.com/jeeftor/abs-mcp/internal/mcpserver"
)

type fixtureEnv struct {
	PlainURL          string
	MetadataURL       string
	Token             string
	ExpectedAudiobook int
	ExpectedEbooks    int
}

func TestABSFixtureLibrariesAndItems(t *testing.T) {
	ctx := context.Background()
	repoRoot := findRepoRoot(t)
	fixtureDir := integrationFixtureRoot(repoRoot)
	env := loadFixtureEnv(t, filepath.Join(fixtureDir, ".env.testing"))

	if os.Getenv("ABS_INTEGRATION_SETUP") == "1" {
		runFixtureSetup(t, repoRoot)
	}

	servers := map[string]string{
		"plain":    env.PlainURL,
		"metadata": env.MetadataURL,
	}

	for name, baseURL := range servers {
		t.Run(name, func(t *testing.T) {
			client, err := abs.NewClient(strings.TrimRight(baseURL, "/"), env.Token)
			if err != nil {
				t.Fatalf("create ABS client: %v", err)
			}

			user, err := client.GetCurrentUser(ctx)
			if err != nil {
				t.Fatalf("get current user from %s fixture: %v", name, err)
			}
			if user.Username == "" {
				t.Fatalf("expected current user from %s fixture to include username", name)
			}

			libraries, err := client.GetLibraries(ctx)
			if err != nil {
				t.Fatalf("get libraries from %s fixture: %v", name, err)
			}
			byName := indexLibrariesByName(libraries)
			expectedCounts := map[string]int{
				"Audiobooks": env.ExpectedAudiobook,
				"Ebooks":     env.ExpectedEbooks,
			}

			for libraryName, expectedCount := range expectedCounts {
				lib, ok := byName[libraryName]
				if !ok {
					t.Fatalf("expected library %q in %s fixture, got %#v", libraryName, name, libraries)
				}

				roundTripLibrary, err := client.GetLibrary(ctx, lib.ID)
				if err != nil {
					t.Fatalf("get %s library %q by ID: %v", name, libraryName, err)
				}
				if roundTripLibrary.Name != libraryName {
					t.Fatalf("expected library ID %q to resolve to %q, got %q", lib.ID, libraryName, roundTripLibrary.Name)
				}

				items, err := client.GetLibraryItems(ctx, lib.ID, 100, 0)
				if err != nil {
					t.Fatalf("get %s library %q items: %v", name, libraryName, err)
				}
				if items.Total != expectedCount {
					t.Fatalf("expected %s library %q to have total %d, got %d", name, libraryName, expectedCount, items.Total)
				}
				if len(items.Results) != expectedCount {
					t.Fatalf("expected %s library %q to return %d results, got %d", name, libraryName, expectedCount, len(items.Results))
				}
				if len(items.Results) == 0 {
					t.Fatalf("expected %s library %q to contain at least one item", name, libraryName)
				}

				allItems, err := client.GetAllLibraryItems(ctx, lib.ID)
				if err != nil {
					t.Fatalf("get all %s library %q items: %v", name, libraryName, err)
				}
				if len(allItems) != expectedCount {
					t.Fatalf("expected all %s library %q items count %d, got %d", name, libraryName, expectedCount, len(allItems))
				}

				item, err := client.GetLibraryItem(ctx, items.Results[0].ID)
				if err != nil {
					t.Fatalf("get %s item %q: %v", name, items.Results[0].ID, err)
				}
				if item.ID != items.Results[0].ID {
					t.Fatalf("expected /api/items/%s to return same item ID, got %q", items.Results[0].ID, item.ID)
				}
				if item.LibraryID != "" && item.LibraryID != lib.ID {
					t.Fatalf("expected item %q library ID %q, got %q", item.ID, lib.ID, item.LibraryID)
				}

				authors, err := client.ListLibraryAuthors(ctx, lib.ID, abs.CatalogListOptions{Limit: 10})
				if err != nil {
					t.Fatalf("get %s library %q authors: %v", name, libraryName, err)
				}
				if authorID := firstIDFromPayload(t, authors, "results"); authorID != "" {
					if _, err := client.GetAuthor(ctx, authorID, []string{"items", "series"}); err != nil {
						t.Fatalf("get %s author %q: %v", name, authorID, err)
					}
				}

				series, err := client.ListLibrarySeries(ctx, lib.ID, abs.CatalogListOptions{Limit: 10})
				if err != nil {
					t.Fatalf("get %s library %q series: %v", name, libraryName, err)
				}
				if seriesID := firstIDFromPayload(t, series, "results"); seriesID != "" {
					if _, err := client.GetSeries(ctx, seriesID, []string{"progress"}); err != nil {
						t.Fatalf("get %s series %q: %v", name, seriesID, err)
					}
				}
			}

			itemsInProgress, err := client.GetItemsInProgress(ctx, 10)
			if err != nil {
				t.Fatalf("get %s current-user items in progress: %v", name, err)
			}
			if _, err := client.GetListeningStats(ctx); err != nil {
				t.Fatalf("get %s current-user listening stats: %v", name, err)
			}
			if _, err := client.ListListeningSessions(ctx, 10, 0); err != nil {
				t.Fatalf("get %s current-user listening sessions: %v", name, err)
			}
			if itemID := firstIDFromPayload(t, itemsInProgress, "libraryItems"); itemID != "" {
				if _, err := client.GetItemProgress(ctx, itemID, ""); err != nil {
					t.Fatalf("get %s current-user item progress %q: %v", name, itemID, err)
				}
			}

			bookmarks, err := client.ListBookmarks(ctx)
			if err != nil {
				t.Fatalf("get %s current-user bookmarks: %v", name, err)
			}
			for _, bookmark := range bookmarks {
				if bookmark.LibraryItemID == "" {
					t.Fatalf("expected %s bookmark to include library item ID: %#v", name, bookmark)
				}
			}

			collections, err := client.ListCollections(ctx)
			if err != nil {
				t.Fatalf("get %s collections: %v", name, err)
			}
			if collectionID := firstIDFromPayload(t, collections, "collections"); collectionID != "" {
				if _, err := client.GetCollection(ctx, collectionID, nil); err != nil {
					t.Fatalf("get %s collection %q: %v", name, collectionID, err)
				}
			}
		})
	}
}

func TestMCPServerAgainstABSFixture(t *testing.T) {
	ctx := context.Background()
	repoRoot := findRepoRoot(t)
	fixtureDir := integrationFixtureRoot(repoRoot)
	env := loadFixtureEnv(t, filepath.Join(fixtureDir, ".env.testing"))

	binaryName := "abs-mcp"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	binaryPath := filepath.Join(t.TempDir(), binaryName)
	build := exec.CommandContext(ctx, "go", "build", "-o", binaryPath, "./cmd/abs-mcp")
	build.Dir = repoRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build MCP server for ABS fixture: %v\n%s", err, output)
	}

	command := exec.CommandContext(ctx, binaryPath)
	command.Dir = repoRoot
	command.Env = append(os.Environ(),
		"ABS_BASE_URL="+env.PlainURL,
		"ABS_API_KEY="+env.Token,
		"ABS_READ_ONLY=true",
	)

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "abs-mcp-fixture-test-client",
		Version: "0.1.0",
	}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatalf("connect MCP server against ABS fixture: %v", err)
	}
	defer session.Close()

	healthResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_health_check",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_health_check: %v", err)
	}
	if healthResult.IsError {
		t.Fatalf("abs_health_check returned tool error: %#v", healthResult.Content)
	}
	var health mcpserver.HealthOutput
	unmarshalStructuredOutput(t, healthResult.StructuredContent, &health)
	if !health.OK || !health.ReadOnly || health.LibraryCount != 2 {
		t.Fatalf("unexpected health output: %#v", health)
	}

	librariesResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_list_libraries",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_list_libraries: %v", err)
	}
	if librariesResult.IsError {
		t.Fatalf("abs_list_libraries returned tool error: %#v", librariesResult.Content)
	}

	var libraries mcpserver.LibrariesOutput
	unmarshalStructuredOutput(t, librariesResult.StructuredContent, &libraries)
	byName := make(map[string]mcpserver.LibrarySummary, len(libraries.Libraries))
	for _, library := range libraries.Libraries {
		byName[library.Name] = library
	}

	audioLibrary, ok := byName["Audiobooks"]
	if !ok {
		t.Fatalf("Audiobooks library not found in MCP output: %#v", libraries.Libraries)
	}
	ebookLibrary, ok := byName["Ebooks"]
	if !ok {
		t.Fatalf("Ebooks library not found in MCP output: %#v", libraries.Libraries)
	}

	itemsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_library_items",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"limit":     env.ExpectedAudiobook,
		},
	})
	if err != nil {
		t.Fatalf("call abs_list_library_items: %v", err)
	}
	if itemsResult.IsError {
		t.Fatalf("abs_list_library_items returned tool error: %#v", itemsResult.Content)
	}

	var items mcpserver.LibraryItemsOutput
	unmarshalStructuredOutput(t, itemsResult.StructuredContent, &items)
	if items.Total != env.ExpectedAudiobook {
		t.Fatalf("Audiobooks total = %d, want %d", items.Total, env.ExpectedAudiobook)
	}
	if len(items.Items) == 0 {
		t.Fatal("expected at least one audiobook item")
	}

	filteredItemsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_library_items",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"limit":     1,
			"offset":    1,
			"sort":      "media.metadata.title",
			"desc":      false,
			"include":   []any{"progress"},
		},
	})
	if err != nil {
		t.Fatalf("call filtered abs_list_library_items: %v", err)
	}
	if filteredItemsResult.IsError {
		t.Fatalf("filtered abs_list_library_items returned tool error: %#v", filteredItemsResult.Content)
	}
	var filteredItems mcpserver.LibraryItemsOutput
	unmarshalStructuredOutput(t, filteredItemsResult.StructuredContent, &filteredItems)
	if filteredItems.Total != env.ExpectedAudiobook || filteredItems.Count != 1 || filteredItems.Page != 1 {
		t.Fatalf("unexpected filtered items output: %#v", filteredItems)
	}
	if filteredItems.Sort != "media.metadata.title" {
		t.Fatalf("filtered sort = %q, want media.metadata.title", filteredItems.Sort)
	}

	itemResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_get_library_item",
		Arguments: map[string]any{
			"itemId": items.Items[0].ID,
		},
	})
	if err != nil {
		t.Fatalf("call abs_get_library_item: %v", err)
	}
	if itemResult.IsError {
		t.Fatalf("abs_get_library_item returned tool error: %#v", itemResult.Content)
	}
	var audioItem mcpserver.LibraryItemOutput
	unmarshalStructuredOutput(t, itemResult.StructuredContent, &audioItem)
	if audioItem.Item.ID != items.Items[0].ID {
		t.Fatalf("audio item ID = %q, want %q", audioItem.Item.ID, items.Items[0].ID)
	}
	if len(audioItem.Item.Files) == 0 {
		t.Fatalf("expected audiobook item to include file summaries: %#v", audioItem.Item)
	}

	ebookItemsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_library_items",
		Arguments: map[string]any{
			"libraryId": ebookLibrary.ID,
			"limit":     env.ExpectedEbooks,
		},
	})
	if err != nil {
		t.Fatalf("call ebook abs_list_library_items: %v", err)
	}
	if ebookItemsResult.IsError {
		t.Fatalf("ebook abs_list_library_items returned tool error: %#v", ebookItemsResult.Content)
	}
	var ebookItems mcpserver.LibraryItemsOutput
	unmarshalStructuredOutput(t, ebookItemsResult.StructuredContent, &ebookItems)
	if ebookItems.Total != env.ExpectedEbooks || len(ebookItems.Items) == 0 {
		t.Fatalf("unexpected ebook items output: %#v", ebookItems)
	}
	ebookItemResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_get_library_item",
		Arguments: map[string]any{
			"itemId": ebookItems.Items[0].ID,
		},
	})
	if err != nil {
		t.Fatalf("call ebook abs_get_library_item: %v", err)
	}
	if ebookItemResult.IsError {
		t.Fatalf("ebook abs_get_library_item returned tool error: %#v", ebookItemResult.Content)
	}
	var ebookItem mcpserver.LibraryItemOutput
	unmarshalStructuredOutput(t, ebookItemResult.StructuredContent, &ebookItem)
	if ebookItem.Item.ID != ebookItems.Items[0].ID {
		t.Fatalf("ebook item ID = %q, want %q", ebookItem.Item.ID, ebookItems.Items[0].ID)
	}
	if len(ebookItem.Item.Files) == 0 {
		t.Fatalf("expected ebook item to include file summaries: %#v", ebookItem.Item)
	}
	if len(items.Items) < 2 {
		t.Fatalf("expected at least two audiobook items for catalog lifecycle fixture coverage, got %d", len(items.Items))
	}

	ebookSearchQuery := ebookItems.Items[0].ID
	ebookSearchResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_search_ebooks",
		Arguments: map[string]any{
			"libraryId": ebookLibrary.ID,
			"query":     ebookSearchQuery,
			"limit":     env.ExpectedEbooks,
		},
	})
	if err != nil {
		t.Fatalf("call abs_search_ebooks: %v", err)
	}
	if ebookSearchResult.IsError {
		t.Fatalf("abs_search_ebooks returned tool error: %#v", ebookSearchResult.Content)
	}
	var ebookSearch mcpserver.SearchEbooksOutput
	unmarshalStructuredOutput(t, ebookSearchResult.StructuredContent, &ebookSearch)
	if ebookSearch.MatchedCount == 0 || len(ebookSearch.Items) == 0 {
		t.Fatalf("expected ebook search to find fixture ebook candidates: %#v", ebookSearch)
	}

	previewResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_preview_ebook_device_send",
		Arguments: map[string]any{
			"libraryId": ebookLibrary.ID,
			"query":     ebookSearchQuery,
		},
	})
	if err != nil {
		t.Fatalf("call abs_preview_ebook_device_send: %v", err)
	}
	if previewResult.IsError {
		t.Fatalf("abs_preview_ebook_device_send returned tool error: %#v", previewResult.Content)
	}
	var preview mcpserver.PreviewEbookDeviceSendOutput
	unmarshalStructuredOutput(t, previewResult.StructuredContent, &preview)
	if preview.CandidateCount == 0 || len(preview.Candidates) == 0 {
		t.Fatalf("expected preview to include fixture ebook candidates: %#v", preview)
	}
	if preview.Ready {
		t.Fatalf("preview unexpectedly ready without a fixture ereader device: %#v", preview)
	}

	searchResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_search_library",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"query":     "Alice",
			"limit":     5,
		},
	})
	if err != nil {
		t.Fatalf("call abs_search_library: %v", err)
	}
	if searchResult.IsError {
		t.Fatalf("abs_search_library returned tool error: %#v", searchResult.Content)
	}

	statsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_get_library_stats",
		Arguments: map[string]any{"libraryId": audioLibrary.ID},
	})
	if err != nil {
		t.Fatalf("call abs_get_library_stats: %v", err)
	}
	if statsResult.IsError {
		t.Fatalf("abs_get_library_stats returned tool error: %#v", statsResult.Content)
	}

	filterDataResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_get_filter_data",
		Arguments: map[string]any{"libraryId": audioLibrary.ID},
	})
	if err != nil {
		t.Fatalf("call abs_get_filter_data: %v", err)
	}
	if filterDataResult.IsError {
		t.Fatalf("abs_get_filter_data returned tool error: %#v", filterDataResult.Content)
	}

	itemsInProgressResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_get_items_in_progress",
		Arguments: map[string]any{"limit": 10},
	})
	if err != nil {
		t.Fatalf("call abs_get_items_in_progress: %v", err)
	}
	if itemsInProgressResult.IsError {
		t.Fatalf("abs_get_items_in_progress returned tool error: %#v", itemsInProgressResult.Content)
	}
	var itemsInProgress mcpserver.ItemsInProgressOutput
	unmarshalStructuredOutput(t, itemsInProgressResult.StructuredContent, &itemsInProgress)
	if itemsInProgress.Data == nil {
		t.Fatal("expected current-user items-in-progress data")
	}
	listeningStatsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_get_listening_stats",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_get_listening_stats: %v", err)
	}
	if listeningStatsResult.IsError {
		t.Fatalf("abs_get_listening_stats returned tool error: %#v", listeningStatsResult.Content)
	}
	var listeningStats mcpserver.ListeningStatsOutput
	unmarshalStructuredOutput(t, listeningStatsResult.StructuredContent, &listeningStats)
	if listeningStats.Data == nil || listeningStats.User.Scope != "currentUser" {
		t.Fatalf("unexpected listening stats output: %#v", listeningStats)
	}
	listeningSessionsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_listening_sessions",
		Arguments: map[string]any{
			"limit": 10,
			"page":  0,
		},
	})
	if err != nil {
		t.Fatalf("call abs_list_listening_sessions: %v", err)
	}
	if listeningSessionsResult.IsError {
		t.Fatalf("abs_list_listening_sessions returned tool error: %#v", listeningSessionsResult.Content)
	}
	var listeningSessions mcpserver.ListeningSessionsOutput
	unmarshalStructuredOutput(t, listeningSessionsResult.StructuredContent, &listeningSessions)
	if listeningSessions.Data == nil || listeningSessions.User.Scope != "currentUser" || listeningSessions.Limit != 10 {
		t.Fatalf("unexpected listening sessions output: %#v", listeningSessions)
	}
	if itemID := firstIDFromPayload(t, itemsInProgress.Data, "libraryItems"); itemID != "" {
		itemProgressResult, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "abs_get_item_progress",
			Arguments: map[string]any{"itemId": itemID},
		})
		if err != nil {
			t.Fatalf("call abs_get_item_progress: %v", err)
		}
		if itemProgressResult.IsError {
			t.Fatalf("abs_get_item_progress returned tool error: %#v", itemProgressResult.Content)
		}
	}

	bookmarksResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_list_bookmarks",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_list_bookmarks: %v", err)
	}
	if bookmarksResult.IsError {
		t.Fatalf("abs_list_bookmarks returned tool error: %#v", bookmarksResult.Content)
	}
	var bookmarks mcpserver.BookmarksOutput
	unmarshalStructuredOutput(t, bookmarksResult.StructuredContent, &bookmarks)
	if bookmarks.Count != len(bookmarks.Bookmarks) {
		t.Fatalf("bookmark count mismatch: %#v", bookmarks)
	}
	if len(bookmarks.Bookmarks) > 0 {
		filteredBookmarksResult, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      "abs_list_bookmarks",
			Arguments: map[string]any{"itemId": bookmarks.Bookmarks[0].LibraryItemID},
		})
		if err != nil {
			t.Fatalf("call filtered abs_list_bookmarks: %v", err)
		}
		if filteredBookmarksResult.IsError {
			t.Fatalf("filtered abs_list_bookmarks returned tool error: %#v", filteredBookmarksResult.Content)
		}
	}

	backupsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_list_backups",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_list_backups: %v", err)
	}
	if backupsResult.IsError {
		t.Fatalf("abs_list_backups returned tool error: %#v", backupsResult.Content)
	}
	var backups mcpserver.BackupsOutput
	unmarshalStructuredOutput(t, backupsResult.StructuredContent, &backups)
	if backups.Count != len(backups.Backups) {
		t.Fatalf("backup count mismatch: %#v", backups)
	}

	authorsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_library_authors",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"limit":     10,
		},
	})
	if err != nil {
		t.Fatalf("call abs_list_library_authors: %v", err)
	}
	if authorsResult.IsError {
		t.Fatalf("abs_list_library_authors returned tool error: %#v", authorsResult.Content)
	}
	var authors mcpserver.CatalogListOutput
	unmarshalStructuredOutput(t, authorsResult.StructuredContent, &authors)
	if authors.Data == nil {
		t.Fatal("expected author list data")
	}
	if authorID := firstIDFromPayload(t, authors.Data, "results"); authorID != "" {
		authorResult, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_get_author",
			Arguments: map[string]any{
				"id":      authorID,
				"include": []any{"items", "series"},
			},
		})
		if err != nil {
			t.Fatalf("call abs_get_author: %v", err)
		}
		if authorResult.IsError {
			t.Fatalf("abs_get_author returned tool error: %#v", authorResult.Content)
		}
	}

	seriesResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_list_library_series",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"limit":     10,
		},
	})
	if err != nil {
		t.Fatalf("call abs_list_library_series: %v", err)
	}
	if seriesResult.IsError {
		t.Fatalf("abs_list_library_series returned tool error: %#v", seriesResult.Content)
	}
	var series mcpserver.CatalogListOutput
	unmarshalStructuredOutput(t, seriesResult.StructuredContent, &series)
	if series.Data == nil {
		t.Fatal("expected series list data")
	}
	if seriesID := firstIDFromPayload(t, series.Data, "results"); seriesID != "" {
		getSeriesResult, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_get_series",
			Arguments: map[string]any{
				"id":      seriesID,
				"include": []any{"progress"},
			},
		})
		if err != nil {
			t.Fatalf("call abs_get_series: %v", err)
		}
		if getSeriesResult.IsError {
			t.Fatalf("abs_get_series returned tool error: %#v", getSeriesResult.Content)
		}
	}

	collectionsResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_list_collections",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call abs_list_collections: %v", err)
	}
	if collectionsResult.IsError {
		t.Fatalf("abs_list_collections returned tool error: %#v", collectionsResult.Content)
	}
	var collections mcpserver.RawOutput
	unmarshalStructuredOutput(t, collectionsResult.StructuredContent, &collections)
	if collections.Data == nil {
		t.Fatal("expected collections data")
	}
	if collectionID := firstIDFromPayload(t, collections.Data, "collections"); collectionID != "" {
		collectionResult, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_get_collection",
			Arguments: map[string]any{
				"id": collectionID,
			},
		})
		if err != nil {
			t.Fatalf("call abs_get_collection: %v", err)
		}
		if collectionResult.IsError {
			t.Fatalf("abs_get_collection returned tool error: %#v", collectionResult.Content)
		}
	}

	metadataObjectResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_get_item_metadata_object",
		Arguments: map[string]any{"itemId": items.Items[0].ID},
	})
	if err != nil {
		t.Fatalf("call abs_get_item_metadata_object: %v", err)
	}
	if metadataObjectResult.IsError {
		t.Fatalf("abs_get_item_metadata_object returned tool error: %#v", metadataObjectResult.Content)
	}

	scanResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_library",
		Arguments: map[string]any{
			"libraryId": audioLibrary.ID,
			"force":     true,
		},
	})
	if err != nil {
		t.Fatalf("call abs_scan_library: %v", err)
	}
	if !scanResult.IsError {
		t.Fatal("expected scan tool to be blocked by read-only mode")
	}

	scanWaitReadOnlyResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_library_and_wait",
		Arguments: map[string]any{
			"libraryId":     audioLibrary.ID,
			"expectedTotal": env.ExpectedAudiobook,
		},
	})
	if err != nil {
		t.Fatalf("call read-only abs_scan_library_and_wait: %v", err)
	}
	if !scanWaitReadOnlyResult.IsError {
		t.Fatal("expected scan-and-wait tool to be blocked by read-only mode")
	}

	scanItemReadOnlyResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_item",
		Arguments: map[string]any{
			"itemId": items.Items[0].ID,
		},
	})
	if err != nil {
		t.Fatalf("call read-only abs_scan_item: %v", err)
	}
	if !scanItemReadOnlyResult.IsError {
		t.Fatal("expected item scan tool to be blocked by read-only mode")
	}

	removeIssuesReadOnlyResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_remove_library_items_with_issues",
		Arguments: map[string]any{
			"libraryId":    audioLibrary.ID,
			"confirmation": "remove issues from " + audioLibrary.ID,
		},
	})
	if err != nil {
		t.Fatalf("call read-only abs_remove_library_items_with_issues: %v", err)
	}
	if !removeIssuesReadOnlyResult.IsError {
		t.Fatal("expected remove-issues tool to be blocked by read-only mode")
	}

	createBackupReadOnlyResult, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_create_backup",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call read-only abs_create_backup: %v", err)
	}
	if !createBackupReadOnlyResult.IsError {
		t.Fatal("expected abs_create_backup to be blocked by read-only mode")
	}
	if !strings.Contains(contentText(createBackupReadOnlyResult.Content), "ABS_READ_ONLY=true") {
		t.Fatalf("expected read-only create backup error, got %#v", createBackupReadOnlyResult.Content)
	}

	resourceResult, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "abs://libraries"})
	if err != nil {
		t.Fatalf("read abs://libraries: %v", err)
	}
	var resourceLibraries mcpserver.LibrariesOutput
	unmarshalResourceContent(t, resourceResult, &resourceLibraries)
	if resourceLibraries.Count != libraries.Count {
		t.Fatalf("resource library count = %d, tool count = %d", resourceLibraries.Count, libraries.Count)
	}

	fixtureStatusResult, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "abs://fixture/status"})
	if err != nil {
		t.Fatalf("read abs://fixture/status: %v", err)
	}
	var fixtureStatus mcpserver.FixtureStatusOutput
	unmarshalResourceContent(t, fixtureStatusResult, &fixtureStatus)
	if !fixtureStatus.Exists || !fixtureStatus.ComposeFilePresent || !fixtureStatus.EnvFilePresent {
		t.Fatalf("unexpected fixture status: %#v", fixtureStatus)
	}
	if !fixtureStatus.TokenConfigured || fixtureStatus.TokenLength != len(env.Token) {
		t.Fatalf("unexpected fixture token status: %#v", fixtureStatus)
	}
	if strings.Contains(fixtureStatusResult.Contents[0].Text, env.Token) {
		t.Fatal("fixture status leaked ABS token")
	}

	badToken := env.Token + "-bad-token-secret"
	badTokenCommand := exec.CommandContext(ctx, "go", "run", "./cmd/abs-mcp")
	badTokenCommand.Dir = repoRoot
	badTokenCommand.Env = append(os.Environ(),
		"ABS_BASE_URL="+env.PlainURL,
		"ABS_API_KEY="+badToken,
		"ABS_READ_ONLY=true",
	)
	badTokenClient := mcp.NewClient(&mcp.Implementation{
		Name:    "abs-mcp-fixture-bad-token-test-client",
		Version: "0.1.0",
	}, nil)
	badTokenSession, err := badTokenClient.Connect(ctx, &mcp.CommandTransport{Command: badTokenCommand}, nil)
	if err != nil {
		t.Fatalf("connect bad-token MCP server against ABS fixture: %v", err)
	}
	defer badTokenSession.Close()
	badTokenResult, err := badTokenSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_health_check",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call bad-token abs_health_check: %v", err)
	}
	if !badTokenResult.IsError {
		t.Fatal("expected bad-token health check to return a tool error")
	}
	badTokenResultJSON, err := json.Marshal(badTokenResult)
	if err != nil {
		t.Fatalf("marshal bad-token tool error: %v", err)
	}
	if strings.Contains(string(badTokenResultJSON), badToken) {
		t.Fatal("bad-token health check leaked ABS token")
	}

	metadataCommand := exec.CommandContext(ctx, "go", "run", "./cmd/abs-mcp")
	metadataCommand.Dir = repoRoot
	metadataCommand.Env = append(os.Environ(),
		"ABS_BASE_URL="+env.MetadataURL,
		"ABS_API_KEY="+env.Token,
		"ABS_READ_ONLY=true",
	)
	metadataClient := mcp.NewClient(&mcp.Implementation{
		Name:    "abs-mcp-fixture-metadata-test-client",
		Version: "0.1.0",
	}, nil)
	metadataSession, err := metadataClient.Connect(ctx, &mcp.CommandTransport{Command: metadataCommand}, nil)
	if err != nil {
		t.Fatalf("connect metadata MCP server against ABS fixture: %v", err)
	}
	defer metadataSession.Close()
	metadataHealthResult, err := metadataSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_health_check",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call metadata abs_health_check: %v", err)
	}
	if metadataHealthResult.IsError {
		t.Fatalf("metadata abs_health_check returned tool error: %#v", metadataHealthResult.Content)
	}
	var metadataHealth mcpserver.HealthOutput
	unmarshalStructuredOutput(t, metadataHealthResult.StructuredContent, &metadataHealth)
	if !metadataHealth.OK || !metadataHealth.ReadOnly || metadataHealth.LibraryCount != 2 {
		t.Fatalf("unexpected metadata health output: %#v", metadataHealth)
	}
	metadataLibrariesResult, err := metadataSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_list_libraries",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call metadata abs_list_libraries: %v", err)
	}
	if metadataLibrariesResult.IsError {
		t.Fatalf("metadata abs_list_libraries returned tool error: %#v", metadataLibrariesResult.Content)
	}
	var metadataLibraries mcpserver.LibrariesOutput
	unmarshalStructuredOutput(t, metadataLibrariesResult.StructuredContent, &metadataLibraries)
	metadataLibraryByName := make(map[string]mcpserver.LibrarySummary, len(metadataLibraries.Libraries))
	for _, library := range metadataLibraries.Libraries {
		metadataLibraryByName[library.Name] = library
	}
	metadataAudioLibrary, ok := metadataLibraryByName["Audiobooks"]
	if !ok {
		t.Fatalf("metadata Audiobooks library not found in MCP output: %#v", metadataLibraries.Libraries)
	}
	metadataLayoutResult, err := metadataSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_find_misorganized_items",
		Arguments: map[string]any{
			"libraryId":  metadataAudioLibrary.ID,
			"convention": "author-title",
			"limit":      env.ExpectedAudiobook,
		},
	})
	if err != nil {
		t.Fatalf("call metadata abs_find_misorganized_items: %v", err)
	}
	if metadataLayoutResult.IsError {
		t.Fatalf("metadata abs_find_misorganized_items returned tool error: %#v", metadataLayoutResult.Content)
	}
	var metadataLayout mcpserver.FindMisorganizedItemsOutput
	unmarshalStructuredOutput(t, metadataLayoutResult.StructuredContent, &metadataLayout)
	assertMessyAudiobookLayoutFindings(t, metadataLayout, env.ExpectedAudiobook)

	prompts, err := session.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		t.Fatalf("list prompts: %v", err)
	}
	if !containsPrompt(prompts, "abs_library_audit") {
		t.Fatalf("abs_library_audit prompt not listed: %#v", prompts.Prompts)
	}

	prompt, err := session.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "abs_library_audit",
		Arguments: map[string]string{"libraryId": audioLibrary.ID},
	})
	if err != nil {
		t.Fatalf("get abs_library_audit prompt: %v", err)
	}
	if !strings.Contains(promptMessageText(t, prompt), audioLibrary.ID) {
		t.Fatalf("prompt did not include library ID %q: %#v", audioLibrary.ID, prompt.Messages)
	}

	mutatingCommand := exec.CommandContext(ctx, "go", "run", "./cmd/abs-mcp")
	mutatingCommand.Dir = repoRoot
	mutatingCommand.Env = append(os.Environ(),
		"ABS_BASE_URL="+env.PlainURL,
		"ABS_API_KEY="+env.Token,
		"ABS_READ_ONLY=false",
	)

	mutatingClient := mcp.NewClient(&mcp.Implementation{
		Name:    "abs-mcp-fixture-mutating-test-client",
		Version: "0.1.0",
	}, nil)
	mutatingSession, err := mutatingClient.Connect(ctx, &mcp.CommandTransport{Command: mutatingCommand}, nil)
	if err != nil {
		t.Fatalf("connect mutating MCP server against ABS fixture: %v", err)
	}
	defer mutatingSession.Close()

	metadataUpdateResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_update_item_metadata",
		Arguments: map[string]any{
			"itemId":      items.Items[0].ID,
			"description": "Updated by abs-mcp fixture test",
			"tags":        []any{"abs-mcp-fixture"},
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_update_item_metadata: %v", err)
	}
	if metadataUpdateResult.IsError {
		t.Fatalf("abs_update_item_metadata returned tool error: %#v", metadataUpdateResult.Content)
	}
	var metadataUpdate mcpserver.ItemMutationOutput
	unmarshalStructuredOutput(t, metadataUpdateResult.StructuredContent, &metadataUpdate)
	if !metadataUpdate.Triggered || metadataUpdate.ItemID != items.Items[0].ID {
		t.Fatalf("unexpected metadata update output: %#v", metadataUpdate)
	}

	progressUpdateResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_update_item_progress",
		Arguments: map[string]any{
			"itemId":      items.Items[0].ID,
			"currentTime": 1,
			"progress":    0.01,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_update_item_progress: %v", err)
	}
	if progressUpdateResult.IsError {
		t.Fatalf("abs_update_item_progress returned tool error: %#v", progressUpdateResult.Content)
	}
	var progressUpdate mcpserver.ProgressMutationOutput
	unmarshalStructuredOutput(t, progressUpdateResult.StructuredContent, &progressUpdate)
	if !progressUpdate.Triggered || progressUpdate.ItemID != items.Items[0].ID {
		t.Fatalf("unexpected progress update output: %#v", progressUpdate)
	}

	catalogSuffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	bookmarkTime := float64(time.Now().UnixNano()%1_000_000) / 1000
	createBookmarkResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_create_bookmark",
		Arguments: map[string]any{
			"itemId": items.Items[0].ID,
			"time":   bookmarkTime,
			"title":  "abs-mcp fixture bookmark",
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_create_bookmark: %v", err)
	}
	if createBookmarkResult.IsError {
		t.Fatalf("abs_create_bookmark returned tool error: %#v", createBookmarkResult.Content)
	}
	var createdBookmark mcpserver.BookmarkMutationOutput
	unmarshalStructuredOutput(t, createBookmarkResult.StructuredContent, &createdBookmark)
	if !createdBookmark.Triggered || createdBookmark.Bookmark.Title == "" {
		t.Fatalf("unexpected create bookmark output: %#v", createdBookmark)
	}

	updateBookmarkResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_update_bookmark",
		Arguments: map[string]any{
			"itemId": items.Items[0].ID,
			"time":   bookmarkTime,
			"title":  "abs-mcp fixture bookmark updated",
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_update_bookmark: %v", err)
	}
	if updateBookmarkResult.IsError {
		t.Fatalf("abs_update_bookmark returned tool error: %#v", updateBookmarkResult.Content)
	}
	var updatedBookmark mcpserver.BookmarkMutationOutput
	unmarshalStructuredOutput(t, updateBookmarkResult.StructuredContent, &updatedBookmark)
	if !updatedBookmark.Triggered || updatedBookmark.Bookmark.Title != "abs-mcp fixture bookmark updated" {
		t.Fatalf("unexpected update bookmark output: %#v", updatedBookmark)
	}

	createBackupResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "abs_create_backup",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call mutating abs_create_backup: %v", err)
	}
	if createBackupResult.IsError {
		t.Fatalf("abs_create_backup returned tool error: %#v", createBackupResult.Content)
	}
	var createdBackup mcpserver.BackupMutationOutput
	unmarshalStructuredOutput(t, createBackupResult.StructuredContent, &createdBackup)
	if !createdBackup.Triggered || createdBackup.Backup.ID == "" {
		t.Fatalf("unexpected create backup output: %#v", createdBackup)
	}

	collectionName := "abs-mcp-fixture-" + catalogSuffix
	createCollectionResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_create_collection",
		Arguments: map[string]any{
			"libraryId":   audioLibrary.ID,
			"name":        collectionName,
			"description": "Created by abs-mcp fixture test",
			"itemIds":     []any{items.Items[0].ID},
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_create_collection: %v", err)
	}
	if createCollectionResult.IsError {
		t.Fatalf("abs_create_collection returned tool error: %s", contentText(createCollectionResult.Content))
	}
	var createdCollection mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, createCollectionResult.StructuredContent, &createdCollection)
	if !createdCollection.Triggered || createdCollection.ID == "" {
		t.Fatalf("unexpected create collection output: %#v", createdCollection)
	}

	updateCollectionResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_update_collection",
		Arguments: map[string]any{
			"collectionId": createdCollection.ID,
			"name":         collectionName + "-updated",
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_update_collection: %v", err)
	}
	if updateCollectionResult.IsError {
		t.Fatalf("abs_update_collection returned tool error: %s", contentText(updateCollectionResult.Content))
	}
	var updatedCollection mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, updateCollectionResult.StructuredContent, &updatedCollection)
	if !updatedCollection.Triggered || updatedCollection.ID != createdCollection.ID {
		t.Fatalf("unexpected update collection output: %#v", updatedCollection)
	}

	if len(items.Items) > 1 {
		addCollectionResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_add_collection_item",
			Arguments: map[string]any{
				"collectionId": createdCollection.ID,
				"itemId":       items.Items[1].ID,
			},
		})
		if err != nil {
			t.Fatalf("call mutating abs_add_collection_item: %v", err)
		}
		if addCollectionResult.IsError {
			t.Fatalf("abs_add_collection_item returned tool error: %s", contentText(addCollectionResult.Content))
		}
		var addCollection mcpserver.CatalogMutationOutput
		unmarshalStructuredOutput(t, addCollectionResult.StructuredContent, &addCollection)
		if !addCollection.Triggered || addCollection.ID != createdCollection.ID {
			t.Fatalf("unexpected add collection output: %#v", addCollection)
		}

		removeCollectionResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_remove_collection_item",
			Arguments: map[string]any{
				"collectionId": createdCollection.ID,
				"itemId":       items.Items[1].ID,
				"confirmation": "remove item " + items.Items[1].ID + " from collection " + createdCollection.ID,
			},
		})
		if err != nil {
			t.Fatalf("call mutating abs_remove_collection_item: %v", err)
		}
		if removeCollectionResult.IsError {
			t.Fatalf("abs_remove_collection_item returned tool error: %s", contentText(removeCollectionResult.Content))
		}
		var removedCollectionItem mcpserver.CatalogMutationOutput
		unmarshalStructuredOutput(t, removeCollectionResult.StructuredContent, &removedCollectionItem)
		if !removedCollectionItem.Triggered || removedCollectionItem.ID != createdCollection.ID {
			t.Fatalf("unexpected remove collection item output: %#v", removedCollectionItem)
		}
	}

	removeInitialCollectionItemResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_remove_collection_item",
		Arguments: map[string]any{
			"collectionId": createdCollection.ID,
			"itemId":       items.Items[0].ID,
			"confirmation": "remove item " + items.Items[0].ID + " from collection " + createdCollection.ID,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_remove_collection_item for initial item: %v", err)
	}
	if removeInitialCollectionItemResult.IsError {
		t.Fatalf("abs_remove_collection_item initial item returned tool error: %s", contentText(removeInitialCollectionItemResult.Content))
	}
	var removedInitialCollectionItem mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, removeInitialCollectionItemResult.StructuredContent, &removedInitialCollectionItem)
	if !removedInitialCollectionItem.Triggered || removedInitialCollectionItem.ID != createdCollection.ID {
		t.Fatalf("unexpected remove initial collection item output: %#v", removedInitialCollectionItem)
	}

	deleteCollectionResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_delete_collection",
		Arguments: map[string]any{
			"collectionId": createdCollection.ID,
			"confirmation": "delete collection " + createdCollection.ID,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_delete_collection: %v", err)
	}
	if deleteCollectionResult.IsError {
		t.Fatalf("abs_delete_collection returned tool error: %s", contentText(deleteCollectionResult.Content))
	}
	var deletedCollection mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, deleteCollectionResult.StructuredContent, &deletedCollection)
	if !deletedCollection.Triggered || deletedCollection.ID != createdCollection.ID {
		t.Fatalf("unexpected delete collection output: %#v", deletedCollection)
	}

	playlistName := "abs-mcp-fixture-playlist-" + catalogSuffix
	createPlaylistResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_create_playlist",
		Arguments: map[string]any{
			"libraryId":   audioLibrary.ID,
			"name":        playlistName,
			"description": "Created by abs-mcp fixture test",
			"items":       []any{map[string]any{"itemId": items.Items[0].ID}},
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_create_playlist: %v", err)
	}
	if createPlaylistResult.IsError {
		t.Fatalf("abs_create_playlist returned tool error: %s", contentText(createPlaylistResult.Content))
	}
	var createdPlaylist mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, createPlaylistResult.StructuredContent, &createdPlaylist)
	if !createdPlaylist.Triggered || createdPlaylist.ID == "" {
		t.Fatalf("unexpected create playlist output: %#v", createdPlaylist)
	}

	updatePlaylistResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_update_playlist",
		Arguments: map[string]any{
			"playlistId": createdPlaylist.ID,
			"name":       playlistName + "-updated",
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_update_playlist: %v", err)
	}
	if updatePlaylistResult.IsError {
		t.Fatalf("abs_update_playlist returned tool error: %s", contentText(updatePlaylistResult.Content))
	}
	var updatedPlaylist mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, updatePlaylistResult.StructuredContent, &updatedPlaylist)
	if !updatedPlaylist.Triggered || updatedPlaylist.ID != createdPlaylist.ID {
		t.Fatalf("unexpected update playlist output: %#v", updatedPlaylist)
	}

	if len(items.Items) > 1 {
		addPlaylistResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_add_playlist_item",
			Arguments: map[string]any{
				"playlistId": createdPlaylist.ID,
				"itemId":     items.Items[1].ID,
			},
		})
		if err != nil {
			t.Fatalf("call mutating abs_add_playlist_item: %v", err)
		}
		if addPlaylistResult.IsError {
			t.Fatalf("abs_add_playlist_item returned tool error: %s", contentText(addPlaylistResult.Content))
		}
		var addPlaylist mcpserver.CatalogMutationOutput
		unmarshalStructuredOutput(t, addPlaylistResult.StructuredContent, &addPlaylist)
		if !addPlaylist.Triggered || addPlaylist.ID != createdPlaylist.ID {
			t.Fatalf("unexpected add playlist output: %#v", addPlaylist)
		}

		removePlaylistResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "abs_remove_playlist_item",
			Arguments: map[string]any{
				"playlistId":   createdPlaylist.ID,
				"itemId":       items.Items[1].ID,
				"confirmation": "remove item " + items.Items[1].ID + " from playlist " + createdPlaylist.ID,
			},
		})
		if err != nil {
			t.Fatalf("call mutating abs_remove_playlist_item: %v", err)
		}
		if removePlaylistResult.IsError {
			t.Fatalf("abs_remove_playlist_item returned tool error: %s", contentText(removePlaylistResult.Content))
		}
		var removedPlaylistItem mcpserver.CatalogMutationOutput
		unmarshalStructuredOutput(t, removePlaylistResult.StructuredContent, &removedPlaylistItem)
		if !removedPlaylistItem.Triggered || removedPlaylistItem.ID != createdPlaylist.ID {
			t.Fatalf("unexpected remove playlist item output: %#v", removedPlaylistItem)
		}
	}

	deletePlaylistResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_delete_playlist",
		Arguments: map[string]any{
			"playlistId":   createdPlaylist.ID,
			"confirmation": "delete playlist " + createdPlaylist.ID,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_delete_playlist: %v", err)
	}
	if deletePlaylistResult.IsError {
		t.Fatalf("abs_delete_playlist returned tool error: %s", contentText(deletePlaylistResult.Content))
	}
	var deletedPlaylist mcpserver.CatalogMutationOutput
	unmarshalStructuredOutput(t, deletePlaylistResult.StructuredContent, &deletedPlaylist)
	if !deletedPlaylist.Triggered || deletedPlaylist.ID != createdPlaylist.ID {
		t.Fatalf("unexpected delete playlist output: %#v", deletedPlaylist)
	}

	scanWaitResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_library_and_wait",
		Arguments: map[string]any{
			"libraryId":                audioLibrary.ID,
			"force":                    false,
			"expectedTotal":            env.ExpectedAudiobook,
			"timeoutSeconds":           60,
			"pollIntervalMilliseconds": 1000,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_scan_library_and_wait: %v", err)
	}
	if scanWaitResult.IsError {
		t.Fatalf("abs_scan_library_and_wait returned tool error: %#v", scanWaitResult.Content)
	}
	var scanWait mcpserver.ScanLibraryAndWaitOutput
	unmarshalStructuredOutput(t, scanWaitResult.StructuredContent, &scanWait)
	if !scanWait.Triggered || !scanWait.Completed || scanWait.TimedOut {
		t.Fatalf("unexpected scan-and-wait output: %#v", scanWait)
	}
	if scanWait.ObservedTotal < env.ExpectedAudiobook {
		t.Fatalf("scan observed total = %d, want at least %d", scanWait.ObservedTotal, env.ExpectedAudiobook)
	}

	scannableItemID := findScannableItemID(t, ctx, env.PlainURL, env.Token, audioLibrary.ID)
	scanItemResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_item",
		Arguments: map[string]any{
			"itemId": scannableItemID,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_scan_item: %v", err)
	}
	if scanItemResult.IsError {
		t.Fatalf("abs_scan_item returned tool error: %#v", scanItemResult.Content)
	}
	var scanItem mcpserver.ScanItemOutput
	unmarshalStructuredOutput(t, scanItemResult.StructuredContent, &scanItem)
	if !scanItem.Triggered || scanItem.ItemID != scannableItemID {
		t.Fatalf("unexpected item scan output: %#v", scanItem)
	}
	if scanItem.Result == "" {
		t.Fatalf("expected ABS item scan result, got %#v", scanItem)
	}

	removedFixtureFile := removeFirstLibraryMediaFile(t, ctx, fixtureDir, env.PlainURL, env.Token, audioLibrary.ID)
	t.Logf("removed fixture file to create ABS missing-item issue: %s", removedFixtureFile)
	rescanAfterRemoveResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_scan_library_and_wait",
		Arguments: map[string]any{
			"libraryId":                audioLibrary.ID,
			"force":                    true,
			"expectedTotal":            env.ExpectedAudiobook,
			"timeoutSeconds":           60,
			"pollIntervalMilliseconds": 1000,
		},
	})
	if err != nil {
		t.Fatalf("call abs_scan_library_and_wait after fixture file removal: %v", err)
	}
	if rescanAfterRemoveResult.IsError {
		t.Fatalf("abs_scan_library_and_wait after fixture file removal returned tool error: %#v", rescanAfterRemoveResult.Content)
	}
	waitForIssueCount(t, ctx, env.PlainURL, env.Token, audioLibrary.ID, 1)

	removeIssuesResult, err := mutatingSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "abs_remove_library_items_with_issues",
		Arguments: map[string]any{
			"libraryId":          audioLibrary.ID,
			"confirmation":       "remove issues from " + audioLibrary.ID,
			"expectedIssueCount": 1,
		},
	})
	if err != nil {
		t.Fatalf("call mutating abs_remove_library_items_with_issues: %v", err)
	}
	if removeIssuesResult.IsError {
		t.Fatalf("abs_remove_library_items_with_issues returned tool error: %#v", removeIssuesResult.Content)
	}
	var removeIssues mcpserver.RemoveLibraryItemsWithIssuesOutput
	unmarshalStructuredOutput(t, removeIssuesResult.StructuredContent, &removeIssues)
	if !removeIssues.Triggered || removeIssues.IssueCountBefore != 1 || removeIssues.RemovedCount != 1 || removeIssues.RemainingIssueCount != 0 {
		t.Fatalf("unexpected remove-issues output: %#v", removeIssues)
	}
}

func indexLibrariesByName(libraries []abs.Library) map[string]abs.Library {
	byName := make(map[string]abs.Library, len(libraries))
	for _, lib := range libraries {
		byName[lib.Name] = lib
	}
	return byName
}

func assertMessyAudiobookLayoutFindings(
	t *testing.T,
	output mcpserver.FindMisorganizedItemsOutput,
	expectedCount int,
) {
	t.Helper()

	if output.CheckedCount != expectedCount || output.MisorganizedCount != expectedCount || output.UnclassifiableCount != 0 {
		t.Fatalf("unexpected layout audit counts for messy metadata fixture: %#v", output)
	}
	if output.ReturnedCount != expectedCount || output.Truncated {
		t.Fatalf("unexpected returned layout findings for messy metadata fixture: %#v", output)
	}
	if output.Convention != "author-title" {
		t.Fatalf("layout convention = %q, want author-title", output.Convention)
	}

	foundAlice := false
	foundCarol := false
	for _, item := range output.Items {
		if item.Organized || !item.Classifiable {
			t.Fatalf("expected classifiable misorganized item, got %#v", item)
		}
		if len(item.Reasons) == 0 {
			t.Fatalf("expected mismatch reasons for item %#v", item)
		}
		if item.ExpectedRelPath == "" || item.CurrentRelPath == "" {
			t.Fatalf("expected current and expected paths for item %#v", item)
		}
		if strings.Contains(item.CurrentRelPath, "unsorted-audio/drop-001") && strings.Contains(item.ExpectedRelPath, "Lewis Carroll/") {
			foundAlice = true
		}
		if strings.Contains(item.CurrentRelPath, "loose") && strings.Contains(item.ExpectedRelPath, "Charles Dickens/") {
			foundCarol = true
		}
	}
	if !foundAlice || !foundCarol {
		t.Fatalf("expected Alice and Christmas Carol messy fixture findings, got %#v", output.Items)
	}
}

func firstIDFromPayload(t *testing.T, payload any, key string) string {
	t.Helper()

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal raw ABS payload: %v", err)
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatalf("unmarshal raw ABS payload: %v", err)
	}
	values, ok := object[key].([]any)
	if !ok || len(values) == 0 {
		return ""
	}
	first, ok := values[0].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := first["id"].(string)
	return id
}

func findScannableItemID(t *testing.T, ctx context.Context, baseURL string, token string, libraryID string) string {
	t.Helper()

	client, err := abs.NewClient(strings.TrimRight(baseURL, "/"), token)
	if err != nil {
		t.Fatalf("create ABS client for item scan discovery: %v", err)
	}
	items, err := client.GetAllLibraryItems(ctx, libraryID)
	if err != nil {
		t.Fatalf("get all library items for item scan discovery: %v", err)
	}
	for _, item := range items {
		if !item.IsFile {
			return item.ID
		}
	}
	t.Skipf("ABS fixture has no directory-backed items in library %s; /api/items/:id/scan rejects file-style items", libraryID)
	return ""
}

func removeFirstLibraryMediaFile(
	t *testing.T,
	ctx context.Context,
	fixtureRoot string,
	baseURL string,
	token string,
	libraryID string,
) string {
	t.Helper()

	client, err := abs.NewClient(strings.TrimRight(baseURL, "/"), token)
	if err != nil {
		t.Fatalf("create ABS client for fixture file removal: %v", err)
	}
	items, err := client.GetAllLibraryItems(ctx, libraryID)
	if err != nil {
		t.Fatalf("get all library items for fixture file removal: %v", err)
	}
	for _, item := range items {
		detail, err := client.GetLibraryItem(ctx, item.ID)
		if err != nil {
			t.Fatalf("get library item %s for fixture file removal: %v", item.ID, err)
		}
		for _, libraryFile := range detail.LibraryFiles {
			if libraryFile.Metadata.Path == "" {
				continue
			}
			hostPath := filepath.Join(fixtureRoot, "runtime", "plain", strings.TrimPrefix(libraryFile.Metadata.Path, "/"))
			if err := os.Remove(hostPath); err != nil {
				t.Fatalf("remove fixture media file %s: %v", hostPath, err)
			}
			return hostPath
		}
	}
	t.Fatal("could not find a library file path to remove")
	return ""
}

func waitForIssueCount(t *testing.T, ctx context.Context, baseURL string, token string, libraryID string, expected int) {
	t.Helper()

	client, err := abs.NewClient(strings.TrimRight(baseURL, "/"), token)
	if err != nil {
		t.Fatalf("create ABS client for issue polling: %v", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		items, err := client.GetAllLibraryItems(ctx, libraryID)
		if err != nil {
			t.Fatalf("get all library items for issue polling: %v", err)
		}
		count := 0
		for _, item := range items {
			if item.IsMissing || item.IsInvalid {
				count++
			}
		}
		if count == expected {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for issue count %d, last count %d", expected, count)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("context canceled while waiting for issue count: %v", ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func loadFixtureEnv(t *testing.T, path string) fixtureEnv {
	t.Helper()

	values := readDotEnv(t, path)
	return fixtureEnv{
		PlainURL:          requiredEnv(t, values, "ABS_PLAIN_URL"),
		MetadataURL:       requiredEnv(t, values, "ABS_METADATA_URL"),
		Token:             requiredEnv(t, values, "ABS_TOKEN"),
		ExpectedAudiobook: requiredIntEnv(t, values, "ABS_EXPECT_AUDIOBOOKS"),
		ExpectedEbooks:    requiredIntEnv(t, values, "ABS_EXPECT_BOOKS"),
	}
}

func readDotEnv(t *testing.T, path string) map[string]string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	values := make(map[string]string)
	for lineNumber, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("parse %s line %d: expected KEY=VALUE", path, lineNumber+1)
		}
		values[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return values
}

func requiredEnv(t *testing.T, values map[string]string, key string) string {
	t.Helper()

	value := values[key]
	if value == "" {
		t.Fatalf("missing %s in test/abs/.env.testing", key)
	}
	return value
}

func requiredIntEnv(t *testing.T, values map[string]string, key string) int {
	t.Helper()

	value := requiredEnv(t, values, key)
	parsed, err := strconv.Atoi(value)
	if err != nil {
		t.Fatalf("parse %s=%q as integer: %v", key, value, err)
	}
	return parsed
}

func integrationFixtureRoot(repoRoot string) string {
	if fixtureRoot := os.Getenv("ABS_FIXTURE_ROOT"); fixtureRoot != "" {
		if filepath.IsAbs(fixtureRoot) {
			return fixtureRoot
		}
		return filepath.Join(repoRoot, fixtureRoot)
	}
	return filepath.Join(repoRoot, "test", "abs")
}

func findRepoRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "test", "abs", ".env.testing")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find repository root containing test/abs/.env.testing")
		}
		dir = parent
	}
}

func runFixtureSetup(t *testing.T, repoRoot string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "make", "abs-dev-reset-scan")
	cmd.Dir = repoRoot
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run make abs-dev-reset-scan: %v\n%s", err, output)
	}
	fmt.Fprintln(os.Stderr, string(output))
}

func unmarshalStructuredOutput(t *testing.T, value any, target any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal structured output: %v", err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("unmarshal structured output: %v", err)
	}
}

func unmarshalResourceContent(t *testing.T, result *mcp.ReadResourceResult, target any) {
	t.Helper()
	if len(result.Contents) != 1 {
		t.Fatalf("resource content length = %d, want 1", len(result.Contents))
	}
	if err := json.Unmarshal([]byte(result.Contents[0].Text), target); err != nil {
		t.Fatalf("unmarshal resource content: %v\n%s", err, result.Contents[0].Text)
	}
}

func contentText(contents []mcp.Content) string {
	parts := make([]string, 0, len(contents))
	for _, content := range contents {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func containsPrompt(result *mcp.ListPromptsResult, name string) bool {
	for _, prompt := range result.Prompts {
		if prompt.Name == name {
			return true
		}
	}
	return false
}

func promptMessageText(t *testing.T, result *mcp.GetPromptResult) string {
	t.Helper()
	if len(result.Messages) != 1 {
		t.Fatalf("prompt message length = %d, want 1", len(result.Messages))
	}
	content, ok := result.Messages[0].Content.(*mcp.TextContent)
	if !ok {
		t.Fatalf("prompt content type = %T, want *mcp.TextContent", result.Messages[0].Content)
	}
	return content.Text
}
