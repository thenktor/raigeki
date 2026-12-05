package utils

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// ParseUUIDSlice parses every valid UUID in str and silently skips the rest.
func ParseUUIDSlice(str []string) []uuid.UUID {
	ret := make([]uuid.UUID, 0, len(str))
	for _, s := range str {
		parsed, err := uuid.Parse(s)
		if err != nil {
			continue
		}
		ret = append(ret, parsed)
	}
	return ret
}

func FlattenArtistNames(artists []*models.Artist) []string {
	names := make([]string, 0)
	for _, a := range artists {
		names = append(names, a.Aliases...)
	}
	return names
}

func FlattenSimpleArtistNames(artists []models.SimpleArtist) []string {
	names := make([]string, 0)
	for _, a := range artists {
		names = append(names, a.Name)
	}
	return names
}

func FlattenMbzArtistCreditNames(artists []mbz.MusicBrainzArtistCredit) []string {
	names := make([]string, len(artists))
	for i, a := range artists {
		names[i] = a.Name
	}
	return names
}

func FlattenArtistIDs(artists []*models.Artist) []int32 {
	ids := make([]int32, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	return ids
}

// Returns the same slice, but with all strings that are equal (with strings.EqualFold)
// included only once
func UniqueIgnoringCase(s []string) []string {
	unique := []string{}

	for _, str := range s {
		isDuplicate := false
		for _, u := range unique {
			if strings.EqualFold(str, u) {
				isDuplicate = true
				break
			}
		}
		if !isDuplicate {
			unique = append(unique, str)
		}
	}

	return unique
}

// Removes duplicates in a string set
func Unique(xs *[]string) {
	found := make(map[string]bool)
	j := 0
	for i, x := range *xs {
		if !found[x] {
			found[x] = true
			(*xs)[j] = (*xs)[i]
			j++
		}
	}
	*xs = (*xs)[:j]
}

// Returns the same slice, but with all entries that contain non ASCII characters removed
func RemoveNonAscii(s []string) []string {
	filtered := []string{}
	for _, str := range s {
		isAscii := true
		for _, r := range str {
			if r > 127 {
				isAscii = false
				break
			}
		}
		if isAscii {
			filtered = append(filtered, str)
		}
	}
	return filtered
}

// Returns only items that are in one slice but not the other
func RemoveInBoth(s, c []string) []string {
	result := []string{}
	set := make(map[string]struct{})

	for _, str := range c {
		set[str] = struct{}{}
	}

	for _, str := range s {
		if _, exists := set[str]; !exists {
			result = append(result, str)
		}
	}

	return result
}

// MoveFirstMatchToFront moves the first string containing the substring to the front of the slice.
func MoveFirstMatchToFront(slice []string, substring string) []string {
	for i, s := range slice {
		if strings.Contains(s, substring) {
			if i == 0 {
				return slice // already at the front
			}
			// Move the matching element to the front
			return append([]string{slice[i]}, append(slice[:i], slice[i+1:]...)...)
		}
	}
	// No match found, return unchanged
	return slice
}

// Taken with little modification from
// https://gist.github.com/dopey/c69559607800d2f2f90b1b1ed4e550fb?permalink_comment_id=3527095#gistcomment-3527095
func GenerateRandomString(length int) (string, error) {
	const letters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz-"
	ret := make([]byte, length)
	for i := range length {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", fmt.Errorf("GenerateRandomString: %w", err)
		}
		ret[i] = letters[num.Int64()]
	}

	return string(ret), nil
}

// Essentially the same as utils.WriteError(w, `{"error": "message"}`, code)
func WriteError(w http.ResponseWriter, message string, code int) {
	http.Error(w, fmt.Sprintf(`{"error":"%s"}`, message), code)
}

// Sets content type and status code, and encodes data to json
func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func FlattenAliases(aliases []models.Alias) []string {
	ret := make([]string, len(aliases))
	for i := range aliases {
		ret[i] = aliases[i].Alias
	}
	return ret
}

func ParseIDParam(r *http.Request, param string) (int32, error) {
	idStr := chi.URLParam(r, param)
	if idStr == "" {
		return 0, fmt.Errorf("ParseIDParam: required parameter %s not provided", param)
	}
	i64, err := strconv.ParseInt(idStr, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("ParseIDParam: parameter %s must be an integer", param)
	}
	i32 := int32(i64)
	return i32, nil
}

// DecodeBody decodes a JSON request body into the given type.
// Returns an error if the body is malformed or cannot be decoded.
func DecodeBody[T any](r *http.Request) (T, error) {
	var body T
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return body, err
	}
	return body, nil
}
