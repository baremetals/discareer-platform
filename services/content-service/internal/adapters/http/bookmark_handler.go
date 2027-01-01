package httpadapter

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"discareer.co.uk/content-service/internal/application"
	"discareer.co.uk/content-service/internal/domain"
)

type BookmarkHandler struct {
	svc *application.BookmarkService
}

func NewBookmarkHandler(svc *application.BookmarkService) *BookmarkHandler {
	return &BookmarkHandler{svc: svc}
}

func (h *BookmarkHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bookmarks/recommendations", withRouteTimeout(crudRouteTimeout, h.listRecommendationBookmarks))
	mux.HandleFunc("GET /api/bookmarks/job-roles", withRouteTimeout(crudRouteTimeout, h.listJobRoleBookmarks))
	mux.HandleFunc("GET /api/bookmarks/articles", withRouteTimeout(crudRouteTimeout, h.listArticleBookmarks))
	mux.HandleFunc("POST /api/bookmarks", withRouteTimeout(crudRouteTimeout, h.createBookmark))
	mux.HandleFunc("DELETE /api/bookmarks/{bookmark_id}", withRouteTimeout(crudRouteTimeout, h.deleteBookmarkByID))
	mux.HandleFunc("DELETE /api/bookmarks/{item_type}/{item_id}", withRouteTimeout(crudRouteTimeout, h.deleteBookmarkByItem))
	mux.HandleFunc("GET /api/bookmarks/check/{item_type}/{item_id}", withRouteTimeout(crudRouteTimeout, h.checkBookmark))
}

type bookmarkDTO struct {
	ID                int64   `json:"id"`
	UserID            int64   `json:"userId"`
	ItemID            int64   `json:"itemId"`
	ItemType          string  `json:"itemType"`
	ArticleDocumentID *string `json:"articleDocumentId"`
	CreatedAt         int64   `json:"createdAt"`
}

type enrichedBookmarkDTO struct {
	ID                int64          `json:"id"`
	UserID            int64          `json:"userId"`
	ItemID            int64          `json:"itemId"`
	ItemType          string         `json:"itemType"`
	ArticleDocumentID *string        `json:"articleDocumentId"`
	CreatedAt         int64          `json:"createdAt"`
	Details           map[string]any `json:"details"`
	Content           map[string]any `json:"content"`
}

func requireCallerUID(w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return "", false
	}
	return uid, true
}

func (h *BookmarkHandler) listRecommendationBookmarks(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	h.writeBookmarkPage(w, r, uid, domain.BookmarkTypeRecommendation, 1, 50)
}

func (h *BookmarkHandler) listJobRoleBookmarks(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	h.writeBookmarkPage(w, r, uid, domain.BookmarkTypeJobRole, 1, 50)
}

func (h *BookmarkHandler) listArticleBookmarks(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	page, limit, err := parsePageLimit(r, domain.DefaultLimit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	h.writeBookmarkPage(w, r, uid, domain.BookmarkTypeArticle, page, limit)
}

func (h *BookmarkHandler) writeBookmarkPage(w http.ResponseWriter, r *http.Request, uid, itemType string, page, limit int) {
	res, err := h.svc.ListBookmarks(r.Context(), uid, itemType, page, limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]enrichedBookmarkDTO, 0, len(res.Items))
	for _, eb := range res.Items {
		items = append(items, enrichedBookmarkDTO{
			ID:                eb.Bookmark.ID,
			UserID:            eb.Bookmark.UserID,
			ItemID:            eb.Bookmark.ItemID,
			ItemType:          eb.Bookmark.ItemType,
			ArticleDocumentID: eb.Bookmark.ArticleDocumentID,
			CreatedAt:         eb.Bookmark.CreatedAt,
			Details:           eb.Details,
			Content:           eb.Details,
		})
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]any{
		"items": items,
		"meta": map[string]int{
			"page":       res.Page,
			"limit":      res.Limit,
			"totalPages": res.TotalPages,
			"totalItems": res.TotalItems,
		},
	})
}

func (h *BookmarkHandler) createBookmark(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	var body struct {
		ItemID            *int64  `json:"itemId"`
		SnakeItemID       *int64  `json:"item_id"`
		ItemType          string  `json:"itemType"`
		SnakeItemType     string  `json:"item_type"`
		ArticleDocumentID *string `json:"articleDocumentId"`
		SnakeArticleDocID *string `json:"article_document_id"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}

	var itemID int64
	if body.ItemID != nil {
		itemID = *body.ItemID
	} else if body.SnakeItemID != nil {
		itemID = *body.SnakeItemID
	}
	itemType := body.ItemType
	if itemType == "" {
		itemType = body.SnakeItemType
	}
	docID := body.ArticleDocumentID
	if docID == nil {
		docID = body.SnakeArticleDocID
	}

	created, err := h.svc.CreateBookmark(r.Context(), uid, domain.CreateBookmarkInput{
		ItemID:            itemID,
		ItemType:          itemType,
		ArticleDocumentID: docID,
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusCreated, "Item bookmarked successfully", bookmarkDTO{
		ID:                created.ID,
		UserID:            created.UserID,
		ItemID:            created.ItemID,
		ItemType:          created.ItemType,
		ArticleDocumentID: created.ArticleDocumentID,
		CreatedAt:         created.CreatedAt,
	})
}

func (h *BookmarkHandler) deleteBookmarkByID(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	bookmarkID, err := strconv.ParseInt(r.PathValue("bookmark_id"), 10, 64)
	if err != nil || bookmarkID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid bookmark_id"})
		return
	}
	if err := h.svc.DeleteBookmarkByID(r.Context(), uid, bookmarkID); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *BookmarkHandler) deleteBookmarkByItem(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	itemType := r.PathValue("item_type")
	itemID, err := strconv.ParseInt(r.PathValue("item_id"), 10, 64)
	if err != nil || itemID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid item_id"})
		return
	}
	if err := h.svc.DeleteBookmarkByItem(r.Context(), uid, itemType, itemID); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *BookmarkHandler) checkBookmark(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireCallerUID(w, r)
	if !ok {
		return
	}
	itemType := r.PathValue("item_type")
	itemID, err := strconv.ParseInt(r.PathValue("item_id"), 10, 64)
	if err != nil || itemID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid item_id"})
		return
	}
	exists, err := h.svc.CheckBookmark(r.Context(), uid, itemType, itemID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCustomResponse(w, http.StatusOK, "Success", map[string]bool{
		"isBookmarked": exists,
	})
}
