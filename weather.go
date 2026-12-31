package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

var (
	httpClient  = &http.Client{Timeout: 10 * time.Second}
	zipPattern  = regexp.MustCompile(`^\d{5}$`)
	errNotFound = errors.New("not found")
)

// conditions maps WMO weather codes (used by Open-Meteo) to text.
var conditions = map[int]string{
	0: "Clear", 1: "Mostly clear", 2: "Partly cloudy", 3: "Overcast",
	45: "Fog", 48: "Freezing fog",
	51: "Light drizzle", 53: "Drizzle", 55: "Heavy drizzle",
	56: "Light freezing drizzle", 57: "Freezing drizzle",
	61: "Light rain", 63: "Rain", 65: "Heavy rain",
	66: "Light freezing rain", 67: "Freezing rain",
	71: "Light snow", 73: "Snow", 75: "Heavy snow", 77: "Snow grains",
	80: "Light showers", 81: "Showers", 82: "Heavy showers",
	85: "Light snow showers", 86: "Heavy snow showers",
	95: "Thunderstorm", 96: "Thunderstorm with hail", 99: "Thunderstorm with heavy hail",
}

func weatherCommand(args []string) string {
	if len(args) != 1 || !zipPattern.MatchString(args[0]) {
		return "Please provide a 5-digit US zip code, e.g. `weather 90210`."
	}
	report, err := getWeather(args[0])
	if errors.Is(err, errNotFound) {
		return "Zip code not found."
	}
	if err != nil {
		log.Printf("weather %s: %v", args[0], err)
		return "Weather is unavailable right now. Try again later."
	}
	return report
}

func getWeather(zip string) (string, error) {
	var location struct {
		Places []struct {
			City  string `json:"place name"`
			State string `json:"state abbreviation"`
			Lat   string `json:"latitude"`
			Lon   string `json:"longitude"`
		} `json:"places"`
	}
	if err := getJSON("https://api.zippopotam.us/us/"+zip, &location); err != nil {
		return "", fmt.Errorf("zip lookup: %w", err)
	}
	if len(location.Places) == 0 {
		return "", errNotFound
	}
	place := location.Places[0]

	query := url.Values{
		"latitude":         {place.Lat},
		"longitude":        {place.Lon},
		"current":          {"temperature_2m,weather_code"},
		"daily":            {"temperature_2m_max,temperature_2m_min"},
		"temperature_unit": {"fahrenheit"},
		"timezone":         {"auto"},
		"forecast_days":    {"1"},
	}
	var forecast struct {
		Current struct {
			Temp float64 `json:"temperature_2m"`
			Code int     `json:"weather_code"`
		} `json:"current"`
		Daily struct {
			High []float64 `json:"temperature_2m_max"`
			Low  []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := getJSON("https://api.open-meteo.com/v1/forecast?"+query.Encode(), &forecast); err != nil {
		// %v, not %w: a 404 here doesn't mean the zip is invalid.
		return "", fmt.Errorf("forecast: %v", err)
	}
	if len(forecast.Daily.High) == 0 || len(forecast.Daily.Low) == 0 {
		return "", errors.New("forecast: missing daily data")
	}

	condition, ok := conditions[forecast.Current.Code]
	if !ok {
		condition = "Unknown"
	}
	return fmt.Sprintf("**%s, %s**\nCurrent Temp: %.0f°F\nConditions: %s\nToday High/Low: %.0f°F / %.0f°F",
		place.City, place.State, forecast.Current.Temp, condition,
		forecast.Daily.High[0], forecast.Daily.Low[0]), nil
}

func getJSON(url string, out any) error {
	return fetch(url, func(r io.Reader) error { return json.NewDecoder(r).Decode(out) })
}

// fetch GETs url and passes the body of a 200 response to decode.
func fetch(url string, decode func(io.Reader) error) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	// Yahoo rejects Go's default User-Agent with 429.
	req.Header.Set("User-Agent", "discord-bot/1.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	return decode(resp.Body)
}
