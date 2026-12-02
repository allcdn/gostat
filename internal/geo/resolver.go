package geo

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ipipdotnet/ipdb-go"
)

type Info struct {
	Country  string
	Region   string
	City     string
	District string
	ISP      string
	Status   string
}

type Resolver interface {
	Lookup(netip.Addr) Info
	Status() (loaded bool, version string)
}

type IPDBResolver struct {
	path string
	db   atomic.Pointer[loadedIPDB]
	mu   sync.Mutex
}

const maxIPDBBytes = 96 << 20

type loadedIPDB struct {
	city     *ipdb.City
	checksum string
	builtAt  time.Time
	fileInfo os.FileInfo
}

func New(path string) *IPDBResolver {
	return &IPDBResolver{path: path}
}

func (r *IPDBResolver) Load() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	db, err := loadIPDB(r.path)
	if err != nil {
		return fmt.Errorf("load qqwry.ipdb: %w", err)
	}
	r.db.Store(db)
	return nil
}

func loadIPDB(path string) (loaded *loadedIPDB, err error) {
	if info, err := os.Stat(path); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("invalid IPDB file type")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxIPDBBytes {
		return nil, errors.New("invalid IPDB file type or size")
	}
	data := make([]byte, int(info.Size()))
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, err
	}
	// The IPDB reader can panic when a damaged file contains out-of-range offsets.
	defer func() {
		if recover() != nil {
			loaded, err = nil, errors.New("invalid IPDB structure")
		}
	}()
	db, err := ipdb.NewCityFromBytes(data)
	if err != nil {
		return nil, err
	}
	if !db.IsIPv4() || !db.IsIPv6() || !slices.Contains(db.Languages(), "CN") {
		return nil, errors.New("qqwry.ipdb must support IPv4, IPv6 and CN records")
	}
	for _, field := range []string{"country_name", "region_name", "city_name", "district_name", "owner_domain", "isp_domain", "country_code", "continent_code"} {
		if !slices.Contains(db.Fields(), field) {
			return nil, fmt.Errorf("qqwry.ipdb is missing field %s", field)
		}
	}
	for _, addr := range []string{"114.114.114.114", "2400:3200::1"} {
		if result, err := db.FindInfo(addr, "CN"); err != nil || result == nil || result.CountryName == "" {
			return nil, errors.New("qqwry.ipdb lookup verification failed")
		}
	}
	return &loadedIPDB{city: db, checksum: fmt.Sprintf("%x", sha256.Sum256(data)), builtAt: db.BuildTime().UTC(), fileInfo: info}, nil
}

func (db *loadedIPDB) matchesFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && os.SameFile(info, db.fileInfo) && info.Size() == db.fileInfo.Size() && info.ModTime().Equal(db.fileInfo.ModTime())
}

func (r *IPDBResolver) Lookup(addr netip.Addr) Info {
	if !addr.IsValid() {
		return Info{Status: "unknown"}
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast() {
		return Info{Status: "local"}
	}
	db := r.db.Load()
	if db == nil {
		return Info{Status: "unavailable"}
	}
	record, err := db.city.FindInfo(addr.String(), "CN")
	if err != nil || record == nil {
		return Info{Status: "unknown"}
	}
	return Info{
		Country:  record.CountryName,
		Region:   record.RegionName,
		City:     record.CityName,
		District: record.DistrictName,
		ISP:      record.IspDomain,
		Status:   "ok",
	}
}

func (r *IPDBResolver) Status() (bool, string) {
	if r.db.Load() == nil {
		return false, ""
	}
	return true, r.path
}

var ErrUnavailable = errors.New("geo resolver unavailable")
