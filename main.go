package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alexflint/go-arg"
	ics "github.com/arran4/golang-ical"
	"github.com/gorilla/mux"
)

type config struct {
	ScheduleURL   string `arg:"env:SCHEDULE_URL, -s, --schedule" help:"URL to the ical schedule" placeholder:"<url>" default:"https://pretalx.hackerhotel.nl/2025/schedule/export/schedule.ics"`
	Token         string `arg:"required,env:TOKEN, -t, --token" help:"Authentication Token" placeholder:"<token>"`
	ListenAddress string `arg:"env:LISTEN_ADDRESS, -l, --listen" help:"Port to listen on" placeholder:"<bind address>" default:"0.0.0.0:5000"`
	DefaultTZ     string `arg:"env:DEFAULT_TZ, --timezone" help:"Default timezone for calendar events" placeholder:"<timezone>" default:"Europe/Amsterdam"`
}

var Config config

// downloadICal downloads an iCal file from a given URL
func downloadICal(url string) ([]byte, error) {
	var client = http.Client{}
	req, err := http.NewRequest("GET", url, nil)
	req.Header.Add("Authorization", "Token "+Config.Token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != 200 {
		return nil, errors.New(fmt.Sprintf("Failed downloading schedule, status code: %d", resp.StatusCode))
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// filterICalByLocation filters events in an iCal data by location and creates a new calendar with those events
func filterICalByLocation(
	icalData []byte,
	locationFilter string,
	timezone string,
) (*ics.Calendar, error) {
	cal, err := ics.ParseCalendar(
		strings.NewReader(string(icalData)),
	)
	if err != nil {
		return nil, err
	}

	// Validate timezone
	_, err = time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("invalid timezone: %s", timezone)
	}

	newCal := ics.NewCalendar()
	newCal.SetTzid(timezone)

	for _, event := range cal.Events() {
		if strings.Contains(event.GetProperty(ics.ComponentPropertyLocation).Value, locationFilter) {
			// Convert event times to the specified timezone
			if start := event.GetProperty(ics.ComponentPropertyDtStart); start != nil {
				start.ICalParameters = map[string][]string{"TZID": {timezone}}
			}
			if end := event.GetProperty(ics.ComponentPropertyDtEnd); end != nil {
				end.ICalParameters = map[string][]string{"TZID": {timezone}}
			}
			newCal.Components = append(newCal.Components, event)
		}
	}

	return newCal, nil
}

func homePage(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintf(w, "Healthy")
	fmt.Println("Endpoint Hit: /")
}

func returnSingleLocation(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	location, err := url.QueryUnescape(vars["id"])
	if err != nil {
		http.Error(w, "Failed to decode location id", http.StatusInternalServerError)
		return
	}

	// Get timezone from query parameter, fallback to default
	timezone, err := url.QueryUnescape(vars["timezone"])
	if timezone == "" {
		timezone = Config.DefaultTZ
	}

	fmt.Printf("returnSingleLocation: %s (tz: %s)\n", location, timezone)

	icalData, err := downloadICal(Config.ScheduleURL)
	if err != nil {
		http.Error(w, "Failed to download iCal file", http.StatusInternalServerError)
		return
	}

	newCal, err := filterICalByLocation(icalData, location, timezone)
	if err != nil {
		http.Error(w, "Failed to filter events: "+err.Error(), http.StatusInternalServerError)
		return
	}

	newICalContent := newCal.Serialize()
	// Set the correct header to serve an iCal file
	w.Header().Set("Content-Type", "text/calendar")
	w.Header().Set("Content-Disposition", "attachment; filename=schedule.ics")
	_, err = w.Write([]byte(newICalContent))
	if err != nil {
		http.Error(w, "Failed to write iCal file", http.StatusInternalServerError)
	}
}

func returnSingleLocationXML(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	location, err := url.QueryUnescape(vars["id"])
	if err != nil {
		http.Error(w, "Failed to decode location id", http.StatusInternalServerError)
		return
	}

	timezone, err := url.QueryUnescape(vars["timezone"])
	if err != nil {
		http.Error(w, "Failed to decode timezone", http.StatusInternalServerError)
		return
	}

	if timezone == "" {
		timezone = Config.DefaultTZ
	}

	fmt.Printf("returnSingleLocationXML: %s (tz: %s)\n", location, timezone)

	icalData, err := downloadICal(Config.ScheduleURL)
	if err != nil {
		http.Error(w, "Failed to download iCal file", http.StatusInternalServerError)
		return
	}

	cal, err := filterICalByLocation(icalData, location, timezone)
	if err != nil {
		http.Error(w, "Failed to filter events: "+err.Error(), http.StatusInternalServerError)
		return
	}

	type Event struct {
		Title     string `xml:"title"`
		Presenter string `xml:"presenter"`
	}

	type Schedule struct {
		Events []Event `xml:"event"`
	}

	type XMLSchedule struct {
		XMLName xml.Name `xml:"schedule"`
		Events  []Event  `xml:"event"`
	}

	var result []Event

	for _, ev := range cal.Events() {
		summary := ev.GetProperty(ics.ComponentPropertySummary).Value
		parts := strings.Split(summary, " - ")
		if len(parts) >= 2 {
			title := strings.ReplaceAll(strings.Join(parts[:len(parts)-1], " - "), `\,`, `,`)
			presenters := strings.ReplaceAll(parts[len(parts)-1], `\,`, `,`)
			result = append(result, Event{Title: title, Presenter: presenters})
		}
	}

	outputStruct := XMLSchedule{
		Events: result,
	}

	output, err := xml.MarshalIndent(outputStruct, "", "  ")
	if err != nil {
		http.Error(w, "Failed to generate XML: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/xml")
	w.Write([]byte(xml.Header))
	w.Write(output)
}

func handleRequests() {
	myRouter := mux.NewRouter().StrictSlash(true)
	myRouter.HandleFunc("/", homePage)
	myRouter.HandleFunc("/location/{id}", returnSingleLocation)
	//myRouter.HandleFunc("/location/{id}/xml/{timezone}", returnSingleLocationXML)
	myRouter.HandleFunc("/location/{id}/xml", returnSingleLocationXML)
	log.Fatal(http.ListenAndServe(Config.ListenAddress, myRouter))
}

func main() {
	arg.MustParse(&Config)

	fmt.Printf("Testing if able to download and parse: %s\n", Config.ScheduleURL)
	icalData, err := downloadICal(Config.ScheduleURL)
	if err != nil {
		fmt.Printf("Failed to download iCal file: %s\n", err.Error())
		return
	}
	_, err = ics.ParseCalendar(strings.NewReader(string(icalData)))
	if err != nil {
		fmt.Printf("Failed to parse iCal: %s\n", err.Error())
		return
	}

	fmt.Printf("Listening on %s, Using schedule: %s\n", Config.ListenAddress, Config.ScheduleURL)
	fmt.Println()
	fmt.Println("Endpoints available:")
	fmt.Printf("http://%s/\n", Config.ListenAddress)
	fmt.Printf("http://%s/location/<name>\n", Config.ListenAddress)
	fmt.Printf("http://%s/location/<name>/xml\n", Config.ListenAddress)
	fmt.Println("Ready and waiting for requests...")
	handleRequests()
}
