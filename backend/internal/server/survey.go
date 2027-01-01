package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Programmer-Den/den-watcher/backend/internal/history"
	"github.com/Programmer-Den/den-watcher/backend/internal/hub"
)

// SurveyStore keeps the floors of the Wi-Fi coverage map and the points
// measured on them. What is not valid is refused with a
// *history.SurveyInputError, and what is not kept is history.ErrNoSurveyItem.
type SurveyStore interface {
	Survey(ctx context.Context, now time.Time) ([]history.SurveyFloor, error)
	AddSurveyFloor(ctx context.Context, name string, rooms []history.SurveyRoom) (int64, error)
	SetSurveyFloor(ctx context.Context, id int64, name string, rooms []history.SurveyRoom) error
	DeleteSurveyFloor(ctx context.Context, id int64) error
	AddSurveyPoint(ctx context.Context, floor int64, x, y float64, device string, at time.Time) (int64, error)
	DeleteSurveyPoint(ctx context.Context, id int64) error
}

// maxFloorBytes is the largest body with a floor: room for the most rooms
// with the longest names.
const maxFloorBytes = 64 << 10

// surveyResponse is the body of GET /api/wifi/survey.
type surveyResponse struct {
	Floors []history.SurveyFloor `json:"floors"`
}

// floorRequest is the body of POST /api/wifi/survey/floors and PUT
// /api/wifi/survey/floors/{id}.
type floorRequest struct {
	Name  string               `json:"name"`
	Rooms []history.SurveyRoom `json:"rooms"`
}

// pointRequest is the body of POST /api/wifi/survey/floors/{id}/points.
type pointRequest struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
	// Phone is the device id of the phone the user carries.
	Phone string `json:"phone"`
}

// surveyAdded is the answer to a new floor or point.
type surveyAdded struct {
	ID int64 `json:"id"`
}

// handleSurvey adds the endpoints of the Wi-Fi coverage map to mux, each
// behind located. Like the places they need no password: they change only
// what the page draws, not what the hub collects.
func handleSurvey(mux *http.ServeMux, store SurveyStore, devices Devices, located func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/wifi/survey", located(func(w http.ResponseWriter, r *http.Request) {
		floors, err := store.Survey(r.Context(), time.Now())
		if err != nil {
			writeSurveyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, surveyResponse{floors})
	}))
	mux.HandleFunc("POST /api/wifi/survey/floors", located(func(w http.ResponseWriter, r *http.Request) {
		var request floorRequest
		if !readJSONUpTo(w, r, &request, maxFloorBytes) {
			return
		}
		id, err := store.AddSurveyFloor(r.Context(), request.Name, request.Rooms)
		if err != nil {
			writeSurveyError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, surveyAdded{id})
	}))
	mux.HandleFunc("PUT /api/wifi/survey/floors/{id}", located(surveyItem(func(w http.ResponseWriter, r *http.Request, id int64) {
		var request floorRequest
		if !readJSONUpTo(w, r, &request, maxFloorBytes) {
			return
		}
		// Left out by mistake, they would all be deleted.
		if request.Rooms == nil {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "a floor needs its rooms, [] for none"})
			return
		}
		writeSurveyChanged(w, store.SetSurveyFloor(r.Context(), id, request.Name, request.Rooms))
	})))
	mux.HandleFunc("DELETE /api/wifi/survey/floors/{id}", located(surveyItem(func(w http.ResponseWriter, r *http.Request, id int64) {
		writeSurveyChanged(w, store.DeleteSurveyFloor(r.Context(), id))
	})))
	mux.HandleFunc("POST /api/wifi/survey/floors/{id}/points", located(surveyItem(func(w http.ResponseWriter, r *http.Request, id int64) {
		// The tap counts from when it reached the hub, whose clock the scans
		// are matched on; the browser's clock may be off.
		at := time.Now()
		var request pointRequest
		if !readJSON(w, r, &request) {
			return
		}
		if request.X == nil || request.Y == nil {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "a point needs x and y"})
			return
		}
		if !slices.ContainsFunc(devices.List(), func(d Device) bool { return d.ID == request.Phone && d.Kind == hub.KindPhone }) {
			writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, "there is no phone with this id"})
			return
		}
		point, err := store.AddSurveyPoint(r.Context(), id, *request.X, *request.Y, request.Phone, at)
		if err != nil {
			writeSurveyError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, surveyAdded{point})
	})))
	mux.HandleFunc("DELETE /api/wifi/survey/points/{id}", located(surveyItem(func(w http.ResponseWriter, r *http.Request, id int64) {
		writeSurveyChanged(w, store.DeleteSurveyPoint(r.Context(), id))
	})))
}

// surveyItem passes on the ID in the path.
func surveyItem(next func(w http.ResponseWriter, r *http.Request, id int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeSurveyError(w, history.ErrNoSurveyItem)
			return
		}
		next(w, r, id)
	}
}

func writeSurveyChanged(w http.ResponseWriter, err error) {
	if err != nil {
		writeSurveyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeSurveyError(w http.ResponseWriter, err error) {
	var input *history.SurveyInputError
	switch {
	case errors.Is(err, history.ErrNoSurveyItem):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.As(err, &input):
		writeJSON(w, http.StatusBadRequest, problemResponse{problemRequest, input.Message})
	default:
		slog.Error("read or change the Wi-Fi coverage map", "error", err)
		http.Error(w, "could not read or change the Wi-Fi coverage map", http.StatusInternalServerError)
	}
}
