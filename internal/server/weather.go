package server

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gregbuehler/vibedeckd/internal/types"
)

type weatherLocation struct {
	city  string
	state string
	zip   string
	color string
}

var weatherLocations = []weatherLocation{
	{city: "Beaverton", state: "OR", zip: "97008", color: "#20394e"},
	{city: "Costa Mesa", state: "CA", zip: "92626", color: "#244843"},
	{city: "Grenada", state: "MS", zip: "38901", color: "#43354d"},
}

type weatherView int

const (
	weatherViewNow weatherView = iota
	weatherViewToday
	weatherViewHourly
	weatherViewCount
)

type weatherSnapshot struct {
	Available           bool
	Temperature         float64
	Humidity            int
	Wind                float64
	Code                int
	IsDay               bool
	TodayAvailable      bool
	TodayHigh           float64
	TodayLow            float64
	TodayRainChance     int
	TodayCode           int
	Sunrise             string
	Sunset              string
	HourlyTemperatures  []float64
	HourlyLabels        []string
	HourlyRainChanceMax int
	UpdatedAt           time.Time
	AttemptedAt         time.Time
	LastError           string
}

type geocodingResponse struct {
	Results []struct {
		Latitude  float64  `json:"latitude"`
		Longitude float64  `json:"longitude"`
		Postcodes []string `json:"postcodes"`
	} `json:"results"`
}

type forecastResponse struct {
	Current struct {
		Temperature float64 `json:"temperature_2m"`
		Humidity    float64 `json:"relative_humidity_2m"`
		Wind        float64 `json:"wind_speed_10m"`
		Code        int     `json:"weather_code"`
		IsDay       int     `json:"is_day"`
	} `json:"current"`
	Hourly struct {
		Time                     []string  `json:"time"`
		Temperature              []float64 `json:"temperature_2m"`
		PrecipitationProbability []float64 `json:"precipitation_probability"`
	} `json:"hourly"`
	Daily struct {
		TemperatureMax              []float64 `json:"temperature_2m_max"`
		TemperatureMin              []float64 `json:"temperature_2m_min"`
		PrecipitationProbabilityMax []float64 `json:"precipitation_probability_max"`
		WeatherCode                 []int     `json:"weather_code"`
		Sunrise                     []string  `json:"sunrise"`
		Sunset                      []string  `json:"sunset"`
	} `json:"daily"`
}

func (s *Server) weatherLoop() {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		bindings := append([]types.Binding(nil), s.config.Bindings...)
		s.mu.RUnlock()
		for _, binding := range bindings {
			if binding.Plugin == "vibedeck.weather" {
				go s.refreshWeatherBinding(binding)
			}
		}
	}
}

func (s *Server) rotateWeather(binding types.Binding, event types.Event) {
	delta, _ := event.Data["delta"].(float64)
	if delta == 0 {
		return
	}
	direction := 1
	if delta < 0 {
		direction = -1
	}
	key := stockBindingKey(binding)
	s.mu.Lock()
	index := s.weatherZones[key]
	index = (index + direction + len(weatherLocations)) % len(weatherLocations)
	s.weatherZones[key] = index
	location := weatherLocations[index]
	snapshot := s.weatherByZIP[location.zip]
	feedback := makeWeatherFeedback(binding, location, snapshot, s.weatherViews[key], time.Now())
	s.mu.Unlock()
	s.setFeedback(feedback)
	go s.refreshWeatherBinding(binding)
}

func (s *Server) cycleWeatherView(binding types.Binding) {
	key := stockBindingKey(binding)
	s.mu.Lock()
	view := (s.weatherViews[key] + 1) % weatherViewCount
	s.weatherViews[key] = view
	index := s.weatherZones[key]
	if index < 0 || index >= len(weatherLocations) {
		index = 0
		s.weatherZones[key] = index
	}
	location := weatherLocations[index]
	snapshot := s.weatherByZIP[location.zip]
	feedback := makeWeatherFeedback(binding, location, snapshot, view, time.Now())
	s.mu.Unlock()
	s.setFeedback(feedback)
	go s.refreshWeatherBinding(binding)
}

func (s *Server) weatherFeedback(binding types.Binding) types.Feedback {
	key := stockBindingKey(binding)
	s.mu.Lock()
	index, exists := s.weatherZones[key]
	if !exists || index < 0 || index >= len(weatherLocations) {
		index = 0
		s.weatherZones[key] = index
	}
	location := weatherLocations[index]
	snapshot := s.weatherByZIP[location.zip]
	feedback := makeWeatherFeedback(binding, location, snapshot, s.weatherViews[key], time.Now())
	s.mu.Unlock()
	return feedback
}

func (s *Server) refreshWeatherBinding(binding types.Binding) {
	key := stockBindingKey(binding)
	now := time.Now()
	s.mu.Lock()
	index, exists := s.weatherZones[key]
	if !exists || index < 0 || index >= len(weatherLocations) {
		index = 0
		s.weatherZones[key] = index
	}
	location := weatherLocations[index]
	snapshot := s.weatherByZIP[location.zip]
	view := s.weatherViews[key]
	refreshAfter := 15 * time.Minute
	if snapshot.LastError != "" {
		refreshAfter = time.Minute
	}
	if !snapshot.AttemptedAt.IsZero() && now.Sub(snapshot.AttemptedAt) < refreshAfter {
		feedback := makeWeatherFeedback(binding, location, snapshot, view, now)
		s.mu.Unlock()
		s.setFeedback(feedback)
		return
	}
	if s.weatherFetching[location.zip] {
		feedback := makeWeatherFeedback(binding, location, snapshot, view, now)
		s.mu.Unlock()
		s.setFeedback(feedback)
		return
	}
	s.weatherFetching[location.zip] = true
	loading := makeWeatherFeedback(binding, location, snapshot, view, now)
	s.mu.Unlock()
	s.setFeedback(loading)

	updated, err := s.fetchWeather(location)
	finished := time.Now()
	s.mu.Lock()
	delete(s.weatherFetching, location.zip)
	previous := s.weatherByZIP[location.zip]
	if err != nil {
		if previous.Available {
			previous.AttemptedAt = finished
			previous.LastError = err.Error()
			updated = previous
		} else {
			updated = weatherSnapshot{AttemptedAt: finished, LastError: err.Error()}
		}
	} else {
		updated.Available = true
		updated.AttemptedAt = finished
		updated.UpdatedAt = finished
	}
	s.weatherByZIP[location.zip] = updated
	currentIndex := s.weatherZones[key]
	stillSelected := currentIndex >= 0 && currentIndex < len(weatherLocations) && weatherLocations[currentIndex].zip == location.zip
	feedback := makeWeatherFeedback(binding, location, updated, s.weatherViews[key], finished)
	s.mu.Unlock()
	if err != nil {
		s.record("plugin", "weather refresh failed for "+location.zip+": "+err.Error(), boolPtr(false))
	}
	if stillSelected {
		s.setFeedback(feedback)
	}
}

func (s *Server) fetchWeather(location weatherLocation) (weatherSnapshot, error) {
	geocodeURL, _ := url.Parse("https://geocoding-api.open-meteo.com/v1/search")
	geocodeQuery := geocodeURL.Query()
	geocodeQuery.Set("name", location.zip)
	geocodeQuery.Set("count", "10")
	geocodeQuery.Set("language", "en")
	geocodeQuery.Set("format", "json")
	geocodeQuery.Set("countryCode", "US")
	geocodeURL.RawQuery = geocodeQuery.Encode()
	var geocoding geocodingResponse
	if err := s.getWeatherJSON(geocodeURL.String(), &geocoding); err != nil {
		return weatherSnapshot{}, fmt.Errorf("geocode ZIP %s: %w", location.zip, err)
	}
	if len(geocoding.Results) == 0 {
		return weatherSnapshot{}, fmt.Errorf("no location found for ZIP %s", location.zip)
	}
	place := geocoding.Results[0]
	for _, result := range geocoding.Results {
		for _, postcode := range result.Postcodes {
			if postcode == location.zip {
				place = result
				goto selected
			}
		}
	}
selected:
	forecastURL, _ := url.Parse("https://api.open-meteo.com/v1/forecast")
	forecastQuery := forecastURL.Query()
	forecastQuery.Set("latitude", fmt.Sprintf("%.5f", place.Latitude))
	forecastQuery.Set("longitude", fmt.Sprintf("%.5f", place.Longitude))
	forecastQuery.Set("current", "temperature_2m,relative_humidity_2m,wind_speed_10m,weather_code,is_day")
	forecastQuery.Set("hourly", "temperature_2m,precipitation_probability")
	forecastQuery.Set("forecast_hours", "6")
	forecastQuery.Set("daily", "temperature_2m_max,temperature_2m_min,precipitation_probability_max,weather_code,sunrise,sunset")
	forecastQuery.Set("forecast_days", "1")
	forecastQuery.Set("temperature_unit", "fahrenheit")
	forecastQuery.Set("wind_speed_unit", "mph")
	forecastQuery.Set("timezone", "auto")
	forecastURL.RawQuery = forecastQuery.Encode()
	var forecast forecastResponse
	if err := s.getWeatherJSON(forecastURL.String(), &forecast); err != nil {
		return weatherSnapshot{}, fmt.Errorf("fetch forecast for ZIP %s: %w", location.zip, err)
	}
	snapshot := weatherSnapshot{
		Available:   true,
		Temperature: forecast.Current.Temperature,
		Humidity:    int(math.Round(forecast.Current.Humidity)),
		Wind:        forecast.Current.Wind,
		Code:        forecast.Current.Code,
		IsDay:       forecast.Current.IsDay == 1,
	}
	if len(forecast.Daily.TemperatureMax) > 0 && len(forecast.Daily.TemperatureMin) > 0 {
		snapshot.TodayAvailable = true
		snapshot.TodayHigh = forecast.Daily.TemperatureMax[0]
		snapshot.TodayLow = forecast.Daily.TemperatureMin[0]
		if len(forecast.Daily.PrecipitationProbabilityMax) > 0 {
			snapshot.TodayRainChance = int(math.Round(forecast.Daily.PrecipitationProbabilityMax[0]))
		}
		if len(forecast.Daily.WeatherCode) > 0 {
			snapshot.TodayCode = forecast.Daily.WeatherCode[0]
		}
		if len(forecast.Daily.Sunrise) > 0 {
			snapshot.Sunrise = forecast.Daily.Sunrise[0]
		}
		if len(forecast.Daily.Sunset) > 0 {
			snapshot.Sunset = forecast.Daily.Sunset[0]
		}
	}
	for index, temperature := range forecast.Hourly.Temperature {
		if index == 6 {
			break
		}
		snapshot.HourlyTemperatures = append(snapshot.HourlyTemperatures, temperature)
		if index < len(forecast.Hourly.Time) {
			snapshot.HourlyLabels = append(snapshot.HourlyLabels, forecastHourLabel(forecast.Hourly.Time[index]))
		} else {
			snapshot.HourlyLabels = append(snapshot.HourlyLabels, "")
		}
		if index < len(forecast.Hourly.PrecipitationProbability) {
			chance := int(math.Round(forecast.Hourly.PrecipitationProbability[index]))
			if chance > snapshot.HourlyRainChanceMax {
				snapshot.HourlyRainChanceMax = chance
			}
		}
	}
	return snapshot, nil
}

func (s *Server) getWeatherJSON(target string, result any) error {
	request, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	response, err := s.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return fmt.Errorf("Open-Meteo returned %s", response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(result); err != nil {
		return fmt.Errorf("decode Open-Meteo response: %w", err)
	}
	return nil
}

func makeWeatherFeedback(binding types.Binding, location weatherLocation, snapshot weatherSnapshot, view weatherView, now time.Time) types.Feedback {
	title := strings.ToUpper(location.city + ", " + location.state + " · " + location.zip)
	display := &types.Display{Kind: "weather", Title: title}
	label := title + "\nLoading weather..."
	if !snapshot.Available {
		display.Mode = weatherViewName(view)
		display.Primary = "--"
		display.Secondary = "LOADING"
		if snapshot.LastError != "" {
			label = title + "\nWeather unavailable"
			display.Secondary = "NO CONNECTION"
		}
	} else {
		switch view {
		case weatherViewToday:
			display.Mode = "today"
			display.Icon = weatherGlyph(snapshot.TodayCode, true)
			if snapshot.TodayAvailable {
				display.Primary = fmt.Sprintf("%.0f° / %.0f°", snapshot.TodayHigh, snapshot.TodayLow)
				display.Secondary = fmt.Sprintf("HIGH / LOW · RAIN %d%%", snapshot.TodayRainChance)
				display.Tertiary = fmt.Sprintf("Sunrise %s · Sunset %s", forecastClockLabel(snapshot.Sunrise), forecastClockLabel(snapshot.Sunset))
				label = fmt.Sprintf("%s\nHigh %.0f°F · Low %.0f°F\nRain %d%%", title, snapshot.TodayHigh, snapshot.TodayLow, snapshot.TodayRainChance)
			} else {
				display.Primary = "-- / --"
				display.Secondary = "FORECAST UNAVAILABLE"
			}
		case weatherViewHourly:
			display.Mode = "hourly"
			display.Secondary = "NEXT 6 HOURS"
			display.Tertiary = fmt.Sprintf("Rain up to %d%%", snapshot.HourlyRainChanceMax)
			display.Sparkline = append([]float64(nil), snapshot.HourlyTemperatures...)
			display.ChartLabels = append([]string(nil), snapshot.HourlyLabels...)
			if len(snapshot.HourlyTemperatures) == 0 {
				display.Secondary = "HOURLY DATA UNAVAILABLE"
			}
			label = fmt.Sprintf("%s\nNext 6 hours\nRain up to %d%%", title, snapshot.HourlyRainChanceMax)
		default:
			display.Mode = "now"
			display.Icon = weatherGlyph(snapshot.Code, snapshot.IsDay)
			display.Primary = fmt.Sprintf("%.0f°F", snapshot.Temperature)
			display.Secondary = weatherDescription(snapshot.Code, snapshot.IsDay)
			display.Tertiary = fmt.Sprintf("Wind %.0f mph · Humidity %d%%", snapshot.Wind, snapshot.Humidity)
			if snapshot.LastError != "" && now.Sub(snapshot.UpdatedAt) > 15*time.Minute {
				display.Tertiary = "Stale · Updated " + shortAge(now.Sub(snapshot.UpdatedAt)) + " ago"
			}
			label = fmt.Sprintf("%s\n%s\n%s", title, display.Primary, display.Secondary)
		}
	}
	return types.Feedback{
		Page: binding.Page, Control: binding.Control, Index: binding.Index,
		Label: label, Value: label, Color: location.color,
		Display: display,
	}
}

func weatherViewName(view weatherView) string {
	switch view {
	case weatherViewToday:
		return "today"
	case weatherViewHourly:
		return "hourly"
	default:
		return "now"
	}
}

func forecastHourLabel(value string) string {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Format("3PM")
		}
	}
	return ""
}

func forecastClockLabel(value string) string {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return strings.ToLower(parsed.Format("3:04PM"))
		}
	}
	return "--"
}

func shortAge(age time.Duration) string {
	if age < time.Hour {
		return fmt.Sprintf("%dm", int(age.Round(time.Minute).Minutes()))
	}
	return fmt.Sprintf("%dh", int(age.Round(time.Hour).Hours()))
}

func weatherDescription(code int, isDay bool) string {
	switch code {
	case 0:
		if isDay {
			return "Clear"
		}
		return "Clear night"
	case 1:
		return "Mostly clear"
	case 2:
		return "Partly cloudy"
	case 3:
		return "Overcast"
	case 45, 48:
		return "Fog"
	case 51, 53, 55, 56, 57:
		return "Drizzle"
	case 61, 63, 65, 66, 67:
		return "Rain"
	case 71, 73, 75, 77:
		return "Snow"
	case 80, 81, 82:
		return "Showers"
	case 85, 86:
		return "Snow showers"
	case 95, 96, 99:
		return "Thunderstorm"
	default:
		return "Weather"
	}
}

func weatherGlyph(code int, isDay bool) string {
	switch code {
	case 0:
		if isDay {
			return "sun"
		}
		return "moon"
	case 1:
		return "sun"
	case 2:
		return "partly-cloudy"
	case 3:
		return "cloud"
	case 45, 48:
		return "fog"
	case 51, 53, 55, 56, 57, 61, 63, 65, 66, 67, 80, 81, 82:
		return "rain"
	case 71, 73, 75, 77, 85, 86:
		return "snow"
	case 95, 96, 99:
		return "storm"
	default:
		return "cloud"
	}
}
